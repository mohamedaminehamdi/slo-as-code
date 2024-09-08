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

// policy is one alert: it fires when any of its window pairs is burning.
type policy struct {
	severity string
	pairs    []windowPair
}

// policies are the multi-window, multi-burn-rate alerts recommended by the
// Google SRE workbook ("Alerting on SLOs"). For a 30d period they work out to
// 14.4x over 1h/5m and 6x over 6h/30m (page), 3x over 1d/2h and 1x over 3d/6h
// (ticket). Thresholds are derived from budgetSpent so other periods scale.
var policies = []policy{
	{spec.Page, []windowPair{
		{time.Hour, 5 * time.Minute, 0.02},
		{6 * time.Hour, 30 * time.Minute, 0.05},
	}},
	{spec.Ticket, []windowPair{
		{24 * time.Hour, 2 * time.Hour, 0.10},
		{72 * time.Hour, 6 * time.Hour, 0.10},
	}},
}

// burnRate returns the burn rate at which budgetSpent of an SLO period's
// error budget is consumed within window. Burning at 1x for the whole period
// spends exactly the budget.
func burnRate(budgetSpent float64, period, window time.Duration) float64 {
	return budgetSpent * float64(period) / float64(window)
}

// windows returns every window used by the policies, shortest first. Each
// gets an error-ratio recording rule.
func windows() []time.Duration {
	var ws []time.Duration
	for _, p := range policies {
		for _, w := range p.pairs {
			for _, d := range []time.Duration{w.short, w.long} {
				if !slices.Contains(ws, d) {
					ws = append(ws, d)
				}
			}
		}
	}
	slices.Sort(ws)
	return ws
}

// Recording rule names. The window is part of the name, e.g.
// slo:sli_error:ratio_rate5m, so each series is selected by name plus the
// slo_service and slo_name labels.
const (
	ratioPrefix     = "slo:sli_error:ratio_rate"
	budgetRemaining = "slo:error_budget_remaining:ratio"
)

func ratioMetric(w time.Duration) string { return ratioPrefix + spec.FormatDuration(w) }

func selector(svc *spec.Service, slo *spec.SLO) string {
	return fmt.Sprintf("{%s=%q,%s=%q}", spec.LabelService, svc.Service, spec.LabelSLO, slo.Name)
}

// num formats f for PromQL and humans, hiding float noise (0.1*3 -> "0.3").
func num(f float64) string { return strconv.FormatFloat(f, 'g', 10, 64) }

type ruleFile struct {
	Groups []ruleGroup `yaml:"groups"`
}

type ruleGroup struct {
	Name  string `yaml:"name"`
	Rules []rule `yaml:"rules"`
}

type rule struct {
	Record      string            `yaml:"record,omitempty"`
	Alert       string            `yaml:"alert,omitempty"`
	Expr        string            `yaml:"expr"`
	Labels      map[string]string `yaml:"labels,omitempty"`
	Annotations map[string]string `yaml:"annotations,omitempty"`
}

const rulesHeader = `# Prometheus rules for service %q, from %s.
# DO NOT EDIT: change the spec and run "slogen generate" instead.
`

// Rules returns a Prometheus rule file with one group per SLO of svc.
func Rules(svc *spec.Service) ([]byte, error) {
	var f ruleFile
	for i := range svc.SLOs {
		g, err := group(svc, &svc.SLOs[i])
		if err != nil {
			return nil, err
		}
		f.Groups = append(f.Groups, g)
	}
	var buf bytes.Buffer
	fmt.Fprintf(&buf, rulesHeader, svc.Service, filepath.Base(svc.File))
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// group builds the rules of one SLO. Recording rules come first: rules in a
// group are evaluated in order, so the alerts always see fresh ratios.
func group(svc *spec.Service, slo *spec.SLO) (ruleGroup, error) {
	g := ruleGroup{Name: fmt.Sprintf("slo:%s:%s", svc.Service, slo.Name)}
	labels := svc.SeriesLabels(slo)
	for _, w := range windows() {
		expr, err := errorRatio(slo.SLI, w)
		if err != nil {
			return g, fmt.Errorf("%s: slo %s: %w", svc.File, slo.Name, err)
		}
		g.Rules = append(g.Rules, rule{Record: ratioMetric(w), Expr: expr, Labels: labels})
	}

	// The error ratio over the whole period is the average of the 5m ratios.
	// That is cheap, unlike rate() over 30d of raw samples, but weighs every
	// 5m step equally regardless of traffic. The labels repeat those of the
	// series read, but without them two SLOs in one file would have identical
	// rules, which promtool flags as duplicates.
	sel := selector(svc, slo)
	period := slo.Period()
	g.Rules = append(g.Rules,
		rule{
			Record: ratioMetric(period),
			Expr:   fmt.Sprintf("avg_over_time(%s%s[%s])", ratioMetric(windows()[0]), sel, spec.FormatDuration(period)),
			Labels: labels,
		},
		rule{
			Record: budgetRemaining,
			Expr:   fmt.Sprintf("1 - (%s%s / %s)", ratioMetric(period), sel, num(slo.ErrorBudget())),
			Labels: labels,
		},
	)
	for _, p := range policies {
		g.Rules = append(g.Rules, alert(svc, slo, p))
	}
	return g, nil
}

// errorRatio returns the PromQL for the fraction of bad events over w.
func errorRatio(sli spec.SLI, w time.Duration) (string, error) {
	total, err := spec.Render(sli.Total, w)
	if err != nil {
		return "", err
	}
	if sli.Errors != "" {
		bad, err := spec.Render(sli.Errors, w)
		return fmt.Sprintf("(%s)\n/\n(%s)", bad, total), err
	}
	good, err := spec.Render(sli.Good, w)
	return fmt.Sprintf("1 - (\n  (%s)\n  /\n  (%s)\n)", good, total), err
}

func alert(svc *spec.Service, slo *spec.SLO, p policy) rule {
	sel := selector(svc, slo)
	period := slo.Period()
	budget := num(slo.ErrorBudget())
	var conds, burns []string
	for _, w := range p.pairs {
		rate := num(burnRate(w.budgetSpent, period, w.long))
		threshold := fmt.Sprintf("(%s * %s)", rate, budget)
		conds = append(conds, fmt.Sprintf("(\n  %s%s > %s\nand\n  %s%s > %s\n)",
			ratioMetric(w.long), sel, threshold, ratioMetric(w.short), sel, threshold))
		long, short := spec.FormatDuration(w.long), spec.FormatDuration(w.short)
		burns = append(burns, fmt.Sprintf("%sx over %s/%s (%s%% of budget in %s)",
			rate, long, short, num(w.budgetSpent*100), long))
	}
	annotations := map[string]string{
		"summary": fmt.Sprintf("%s %s SLO is burning its error budget too fast", svc.Service, slo.Name),
		"description": fmt.Sprintf("Error budget burn rate is above %s. Objective: %s%% over %s.",
			strings.Join(burns, " or "), num(slo.Objective), spec.FormatDuration(period)),
	}
	if slo.Alerting.RunbookURL != "" {
		annotations["runbook_url"] = slo.Alerting.RunbookURL
	}
	return rule{
		Alert:       svc.AlertName(slo),
		Expr:        strings.Join(conds, "\nor\n"),
		Labels:      slo.Alerting.RouteLabels(p.severity),
		Annotations: annotations,
	}
}
