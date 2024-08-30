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

