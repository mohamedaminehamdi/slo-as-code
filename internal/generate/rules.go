// Package generate turns validated SLO specs into Prometheus rule files and
// Grafana dashboards.
package generate

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/mohamedaminehamdi/slo-as-code/internal/spec"
)

// windowPair is one condition of a multi-window alert: the error rate must
// exceed the threshold over both windows. The long window gives precision; the
// short one lets the alert resolve soon after the problem stops.
type windowPair struct {
	long, short time.Duration
	// budgetSpent is the fraction of the SLO period's error budget spent
	// within the long window at the threshold burn rate.
	budgetSpent float64
}

