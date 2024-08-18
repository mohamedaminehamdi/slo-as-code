package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	invalid := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(invalid, []byte("service: x\nslos: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()

	tests := []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{"no args", nil, 2, "", "Usage:"},
		{"unknown command", []string{"deploy"}, 2, "", `unknown command "deploy"`},
		{"missing -f", []string{"validate"}, 2, "", "-f is required"},
		{"bad flag", []string{"generate", "-x"}, 2, "", "flag provided but not defined"},
		{"version", []string{"version"}, 0, "dev", ""},
		{"validate examples", []string{"validate", "-f", "../../examples"}, 0, "ok: 3 services, 4 SLOs", ""},
		{"validate invalid", []string{"validate", "-f", invalid}, 1, "", invalid + ":2: slos: at least one SLO is required"},
		{"generate invalid", []string{"generate", "-f", invalid, "-o", out}, 1, "", "at least one SLO is required"},
		{"generate examples", []string{"generate", "-f", "../../examples", "-o", out}, 0, "wrote " + filepath.Join(out, "rules", "checkout-api.yaml"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr); code != tt.code {
				t.Errorf("exit code %d, want %d; stderr:\n%s", code, tt.code, stderr.String())
			}
			if !strings.Contains(stdout.String(), tt.stdout) {
				t.Errorf("stdout %q does not contain %q", stdout.String(), tt.stdout)
			}
			if !strings.Contains(stderr.String(), tt.stderr) {
				t.Errorf("stderr %q does not contain %q", stderr.String(), tt.stderr)
			}
		})
	}

	// generate writes one rule file and one dashboard per service.
	for _, f := range []string{"rules/search-api.yaml", "dashboards/search-api.json", "rules/order-events-consumer.yaml"} {
		if info, err := os.Stat(filepath.Join(out, f)); err != nil || info.Size() == 0 {
			t.Errorf("%s not written: %v", f, err)
		}
	}
}
