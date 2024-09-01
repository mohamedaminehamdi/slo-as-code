package generate

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/mohamedaminehamdi/slo-as-code/internal/spec"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

const day = 24 * time.Hour

func TestBurnRate(t *testing.T) {
	tests := []struct {
		name        string
		budgetSpent float64
		period      time.Duration
		window      time.Duration
		want        string
	}{
		// The four thresholds of the SRE workbook, for a 30d period.
		{"page fast", 0.02, 30 * day, time.Hour, "14.4"},
		{"page slow", 0.05, 30 * day, 6 * time.Hour, "6"},
		{"ticket fast", 0.10, 30 * day, day, "3"},
		{"ticket slow", 0.10, 30 * day, 3 * day, "1"},
		// Other periods keep the budget fraction and scale the burn rate.
		{"28d page fast", 0.02, 28 * day, time.Hour, "13.44"},
		{"28d ticket slow", 0.10, 28 * day, 3 * day, "0.9333333333"},
		{"7d page slow", 0.05, 7 * day, 6 * time.Hour, "1.4"},
		// Spending the whole budget over the whole period is 1x by definition.
		{"identity", 1, 30 * day, 30 * day, "1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := num(burnRate(tt.budgetSpent, tt.period, tt.window)); got != tt.want {
				t.Errorf("burnRate(%v, %v, %v) = %s, want %s", tt.budgetSpent, tt.period, tt.window, got, tt.want)
			}
		})
	}
}

func TestNum(t *testing.T) {
	tests := map[float64]string{
		(100 - 99.9) / 100:   "0.001",
		(100 - 99.99) / 100:  "0.0001",
		(100 - 99.999) / 100: "1e-05", // valid PromQL
		0.1 * 100:            "10",
		14.4:                 "14.4",
	}
	for in, want := range tests {
		if got := num(in); got != want {
			t.Errorf("num(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestWindows(t *testing.T) {
	want := []time.Duration{5 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 6 * time.Hour, day, 3 * day}
	if got := windows(); !slices.Equal(got, want) {
		t.Errorf("windows() = %v, want %v", got, want)
	}
	if longest := windows()[len(windows())-1]; longest >= spec.MinWindow {
		t.Errorf("longest alert window %v must be shorter than spec.MinWindow %v", longest, spec.MinWindow)
	}
}

// TestGolden renders every example spec and compares the output with
// testdata/. After an intentional change, run: go test ./internal/generate -update
func TestGolden(t *testing.T) {
	svcs, err := spec.Load("../../examples")
	if err != nil {
		t.Fatal(err)
	}
	for _, svc := range svcs {
		t.Run(svc.Service, func(t *testing.T) {
			rules, err := Rules(svc)
			if err != nil {
				t.Fatal(err)
			}
			if err := yaml.Unmarshal(rules, new(ruleFile)); err != nil {
				t.Errorf("rules are not valid YAML: %v", err)
			}
			golden(t, svc.Service+".rules.yaml", rules)

			dash, err := Dashboard(svc)
			if err != nil {
				t.Fatal(err)
			}
			if !json.Valid(dash) {
				t.Error("dashboard is not valid JSON")
			}
			golden(t, svc.Service+".dashboard.json", dash)
		})
	}
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/generate -update to create it)", err)
	}
	if bytes.Equal(got, want) {
		return
	}
	g, w := bytes.Split(got, []byte("\n")), bytes.Split(want, []byte("\n"))
	i := 0
	for i < len(g) && i < len(w) && bytes.Equal(g[i], w[i]) {
		i++
	}
	line := func(ls [][]byte) string {
		if i < len(ls) {
			return string(ls[i])
		}
		return "<EOF>"
	}
	t.Errorf("output differs from %s at line %d:\n got: %s\nwant: %s\nIf intended, run go test ./internal/generate -update and review the diff.",
		path, i+1, line(g), line(w))
}
