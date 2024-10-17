package spec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// valid is a minimal correct spec. Test cases change one line of it, so the
// line numbers in expected errors refer to this layout.
const valid = `service: checkout-api
slos:
  - name: availability
    objective: 99.9
    sli:
      errors: sum(rate(http_requests_total{code=~"5.."}[{{.window}}]))
      total: sum(rate(http_requests_total[{{.window}}]))
`

func TestParseValidation(t *testing.T) {
	replace := func(from, to string) string {
		if !strings.Contains(valid, from) {
			t.Fatalf("test setup: %q not in spec", from)
		}
		return strings.Replace(valid, from, to, 1)
	}
	tests := []struct {
		name string
		spec string
		want []string // substrings of the error; none means valid
	}{
		{name: "valid", spec: valid},
		{
			name: "all optional fields",
			spec: valid + `    window: 28d
    labels: {tier: "1"}
    alerting:
      name: CheckoutDown
      runbook_url: https://runbooks.example.com/checkout
      page: {labels: {route: oncall}}
      ticket: {labels: {route: backlog}}
`,
		},
		{name: "empty file", spec: "", want: []string{"t.yaml: file is empty"}},
		{name: "syntax error", spec: "service: [", want: []string{"t.yaml:1: "}},
		{name: "multiple documents", spec: valid + "---\n" + valid, want: []string{"t.yaml: multiple YAML documents"}},
		{
			name: "unknown field",
			spec: replace("objective:", "objectve:"),
			want: []string{`t.yaml:4: unknown field "objectve"`},
		},
		{
			name: "wrong type",
			spec: replace("objective: 99.9", "objective: high"),
			want: []string{"t.yaml:4: cannot unmarshal !!str `high` into float64"},
		},
		{
			name: "missing service",
			spec: replace("service: checkout-api\n", ""),
			want: []string{"t.yaml:1: service: is required"},
		},
		{
			name: "bad service name",
			spec: replace("checkout-api", "Checkout API"),
			want: []string{`t.yaml:1: service: must be lowercase letters, digits, '-' or '_', starting with a letter, got "Checkout API"`},
		},
		{
			name: "service name too long",
			spec: replace("checkout-api", strings.Repeat("a", 37)),
			want: []string{"t.yaml:1: service: must be at most 36 characters"},
		},
		{
			name: "no slos",
			spec: "service: checkout-api\nslos: []\n",
			want: []string{"t.yaml:2: slos: at least one SLO is required"},
		},
		{
			name: "missing objective",
			spec: replace("    objective: 99.9\n", ""),
			want: []string{"t.yaml:3: slos[0].objective: is required"},
		},
		{
			name: "objective out of range",
			spec: replace("99.9", "100"),
			want: []string{"t.yaml:4: slos[0].objective: must be a percentage between 0 and 100 (exclusive), got 100"},
		},
		{
			name: "invalid window",
			spec: valid + "    window: 30 days\n",
			want: []string{`t.yaml:8: slos[0].window: invalid duration "30 days"`},
		},
		{
			name: "window too short",
			spec: valid + "    window: 3d\n",
			want: []string{"t.yaml:8: slos[0].window: must be at least 7d, got 3d"},
		},
		{
			name: "good and errors",
			spec: replace("      total:", "      good: sum(rate(ok_total[{{.window}}]))\n      total:"),
			want: []string{"t.yaml:5: slos[0].sli: set only one of good or errors"},
		},
		{
			name: "neither good nor errors",
			spec: replace(`      errors: sum(rate(http_requests_total{code=~"5.."}[{{.window}}]))`+"\n", ""),
			want: []string{"t.yaml:5: slos[0].sli: set either good or errors, plus total"},
		},
		{
			name: "missing total",
			spec: replace("      total: sum(rate(http_requests_total[{{.window}}]))\n", ""),
			want: []string{"t.yaml:5: slos[0].sli.total: is required"},
		},
		{
			name: "query without placeholder",
			spec: replace("http_requests_total[{{.window}}]", "http_requests_total[5m]"),
			want: []string{"t.yaml:7: slos[0].sli.total: must use the {{.window}} placeholder"},
		},
		{
			name: "misspelled placeholder",
			spec: replace("[{{.window}}]))\n      total", "[{{.windw}}]))\n      total"),
			want: []string{`t.yaml:6: slos[0].sli.errors: invalid template: `, `map has no entry for key "windw"`},
		},
		{
			name: "duplicate slo name",
			spec: valid + strings.SplitN(valid, "slos:\n", 2)[1],
			want: []string{`t.yaml:8: slos[1].name: duplicate SLO name "availability"`},
		},
		{
			name: "invalid label name",
			spec: valid + "labels: {team-name: payments}\n",
			want: []string{"t.yaml:8: labels.team-name: invalid label name"},
		},
		{
			name: "reserved label",
			spec: valid + "    labels: {slo_name: other, __meta: x}\n",
			want: []string{
				"t.yaml:8: slos[0].labels.__meta: label name is reserved",
				"t.yaml:8: slos[0].labels.slo_name: label name is reserved",
			},
		},
		{
			name: "invalid alert name",
			spec: valid + "    alerting: {name: checkout-down}\n",
			want: []string{"t.yaml:8: slos[0].alerting.name: must match"},
		},
		{
			name: "page and ticket labels equal",
			spec: valid + "    alerting:\n      page: {labels: {severity: high}}\n      ticket: {labels: {severity: high}}\n",
			want: []string{"t.yaml:8: slos[0].alerting: page and ticket labels must differ"},
		},
		{
			name: "every error is reported",
			spec: replace("99.9", "-1") + "    window: 1d\n",
			want: []string{"slos[0].objective:", "slos[0].window:"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse("t.yaml", []byte(tt.spec))
			if len(tt.want) == 0 {
				if err != nil {
					t.Fatalf("unexpected error:\n%v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected an error containing %q", tt.want)
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error does not contain %q:\n%v", w, err)
				}
			}
		})
	}
}

func TestLoad(t *testing.T) {
	t.Run("examples are valid", func(t *testing.T) {
		svcs, err := Load("../../examples")
		if err != nil {
			t.Fatal(err)
		}
		if len(svcs) < 2 {
			t.Fatalf("got %d services, want at least 2", len(svcs))
		}
	})
	t.Run("duplicate service across files", func(t *testing.T) {
		dir := t.TempDir()
		for _, f := range []string{"a.yaml", "b.yml"} {
			if err := os.WriteFile(filepath.Join(dir, f), []byte(valid), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		_, err := Load(dir)
		want := filepath.Join(dir, "b.yml") + `:1: service: "checkout-api" is already defined in ` + filepath.Join(dir, "a.yaml")
		if err == nil || err.Error() != want {
			t.Fatalf("got error %v, want %s", err, want)
		}
	})
	t.Run("errors from all files", func(t *testing.T) {
		dir := t.TempDir()
		for _, f := range []string{"a.yaml", "b.yaml"} {
			if err := os.WriteFile(filepath.Join(dir, f), []byte("service: x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		_, err := Load(dir)
		if err == nil || !strings.Contains(err.Error(), "a.yaml:1:") || !strings.Contains(err.Error(), "b.yaml:1:") {
			t.Fatalf("want errors for both files, got %v", err)
		}
	})
	t.Run("empty directory", func(t *testing.T) {
		if _, err := Load(t.TempDir()); err == nil || !strings.Contains(err.Error(), "no *.yaml or *.yml spec files") {
			t.Fatalf("got %v", err)
		}
	})
}

func TestDuration(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
		out  string // FormatDuration of the parsed value
	}{
		{"5m", 5 * time.Minute, "5m"},
		{"90m", 90 * time.Minute, "90m"},
		{"60m", time.Hour, "1h"},
		{"48h", 48 * time.Hour, "2d"},
		{"28d", 28 * day, "28d"},
		{"4w", 28 * day, "28d"},
	}
	for _, tt := range tests {
		got, err := ParseDuration(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("ParseDuration(%q) = %v, %v; want %v", tt.in, got, err, tt.want)
		}
		if s := FormatDuration(got); s != tt.out {
			t.Errorf("FormatDuration(%v) = %q, want %q", got, s, tt.out)
		}
	}
	for _, bad := range []string{"", "0d", "30", "1.5h", "1d12h", "30s", "-1d", "123456d"} {
		if _, err := ParseDuration(bad); err == nil {
			t.Errorf("ParseDuration(%q) succeeded, want error", bad)
		}
	}
}

func TestDerivedFields(t *testing.T) {
	s, err := Parse("t.yaml", []byte(valid+"    labels: {tier: \"1\"}\n"))
	if err != nil {
		t.Fatal(err)
	}
	slo := &s.SLOs[0]
	if got := slo.Period(); got != DefaultWindow {
		t.Errorf("Period() = %v, want default %v", got, DefaultWindow)
	}
	if got := s.AlertName(slo); got != "CheckoutApiAvailabilityErrorBudgetBurn" {
		t.Errorf("AlertName() = %q", got)
	}
	if got := slo.Alerting.RouteLabels(Ticket); len(got) != 1 || got["severity"] != Ticket {
		t.Errorf("RouteLabels(Ticket) = %v, want default severity", got)
	}
	ls := s.SeriesLabels(slo)
	if ls[LabelService] != "checkout-api" || ls[LabelSLO] != "availability" || ls["tier"] != "1" {
		t.Errorf("SeriesLabels() = %v", ls)
	}
	q, err := Render(slo.SLI.Total, 6*time.Hour)
	if err != nil || q != "sum(rate(http_requests_total[6h]))" {
		t.Errorf("Render() = %q, %v", q, err)
	}
}
