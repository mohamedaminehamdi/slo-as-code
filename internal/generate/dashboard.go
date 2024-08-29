package generate

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/mohamedaminehamdi/slo-as-code/internal/spec"
)

// Only the subset of the Grafana dashboard model that slogen sets.
type dashboard struct {
	UID           string     `json:"uid"`
	Title         string     `json:"title"`
	Tags          []string   `json:"tags"`
	Timezone      string     `json:"timezone"`
	Editable      bool       `json:"editable"`
	SchemaVersion int        `json:"schemaVersion"`
	Time          timeRange  `json:"time"`
	Refresh       string     `json:"refresh"`
	Templating    templating `json:"templating"`
	Panels        []panel    `json:"panels"`
}

type timeRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type templating struct {
	List []variable `json:"list"`
}

type variable struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Type  string `json:"type"`
	Query string `json:"query"`
}

type panel struct {
	ID          int            `json:"id"`
	Type        string         `json:"type"`
	Title       string         `json:"title"`
	Description string         `json:"description,omitempty"`
	GridPos     gridPos        `json:"gridPos"`
	Datasource  *datasource    `json:"datasource,omitempty"`
	Targets     []target       `json:"targets,omitempty"`
	FieldConfig *fieldConfig   `json:"fieldConfig,omitempty"`
	Options     map[string]any `json:"options,omitempty"`
}

type gridPos struct {
	H int `json:"h"`
	W int `json:"w"`
	X int `json:"x"`
	Y int `json:"y"`
}

type datasource struct {
	Type string `json:"type"`
	UID  string `json:"uid"`
}

type target struct {
	RefID        string      `json:"refId"`
	Expr         string      `json:"expr"`
	LegendFormat string      `json:"legendFormat"`
	Datasource   *datasource `json:"datasource"`
}

type fieldConfig struct {
	Defaults  fieldDefaults `json:"defaults"`
	Overrides []any         `json:"overrides"`
}

type fieldDefaults struct {
	Unit       string            `json:"unit"`
	Decimals   int               `json:"decimals,omitempty"`
	Color      map[string]string `json:"color"`
	Thresholds thresholds        `json:"thresholds"`
	Custom     map[string]any    `json:"custom,omitempty"`
}

type thresholds struct {
	Mode  string `json:"mode"`
	Steps []step `json:"steps"`
}

// step is a threshold; the first step has a nil Value (from -Inf).
type step struct {
	Color string   `json:"color"`
	Value *float64 `json:"value"`
}

// prom refers to the dashboard's "datasource" variable, so the dashboard
// works with whichever Prometheus data source the viewer picks.
var prom = &datasource{Type: "prometheus", UID: "${datasource}"}

var (
	statOptions = map[string]any{
		"reduceOptions": map[string]any{"calcs": []string{"lastNotNull"}, "fields": "", "values": false},
		"colorMode":     "value",
		"graphMode":     "area",
		"justifyMode":   "auto",
		"orientation":   "auto",
		"textMode":      "value",
	}
	timeseriesOptions = map[string]any{
		"legend":  map[string]any{"displayMode": "list", "placement": "bottom", "showLegend": true},
		"tooltip": map[string]any{"mode": "multi", "sort": "desc"},
	}
	timeseriesCustom = map[string]any{
		"lineWidth":       1,
		"fillOpacity":     0,
		"showPoints":      "never",
		"thresholdsStyle": map[string]any{"mode": "dashed"},
	}
)

// Dashboard returns a Grafana dashboard for svc with one row per SLO: the SLI
// and remaining error budget over the SLO period, the SLI over time, and the
// burn rate against every alert threshold.
func Dashboard(svc *spec.Service) ([]byte, error) {
	d := dashboard{
		UID:           "slo-" + svc.Service,
		Title:         "SLOs / " + svc.Service,
		Tags:          []string{"slo", svc.Service},
		Timezone:      "browser",
		Editable:      true,
		SchemaVersion: 39,
		Time:          timeRange{From: "now-7d", To: "now"},
		Refresh:       "1m",
		Templating: templating{List: []variable{
			{Name: "datasource", Label: "Data source", Type: "datasource", Query: "prometheus"},
		}},
	}
	id := 0
	add := func(p panel) {
		id++
		p.ID = id
		d.Panels = append(d.Panels, p)
	}
	for i := range svc.SLOs {
		slo := &svc.SLOs[i]
		y := i * 9 // each SLO takes a 1-high row plus 8-high panels
		sel := selector(svc, slo)
		period := spec.FormatDuration(slo.Period())
		budget := num(slo.ErrorBudget())

		add(panel{
			Type:        "row",
			Title:       fmt.Sprintf("%s: %s%% over %s", slo.Name, num(slo.Objective), period),
			Description: slo.Description,
			GridPos:     gridPos{H: 1, W: 24, Y: y},
		})

		sli := newPanel("stat", "SLI ("+period+")", gridPos{H: 4, W: 4, X: 0, Y: y + 1}, "percentunit",
			[]step{{Color: "red"}, {Color: "green", Value: ptr(slo.Objective / 100)}},
			"1 - "+ratioMetric(slo.Period())+sel, "SLI")
		sli.Description = "Share of good events over the SLO period. Green when meeting the objective."
		sli.FieldConfig.Defaults.Decimals = 3
		sli.Options = statOptions
		add(sli)

		remaining := newPanel("stat", "Error budget remaining", gridPos{H: 4, W: 4, X: 0, Y: y + 5}, "percentunit",
			[]step{{Color: "red"}, {Color: "orange", Value: ptr(0)}, {Color: "green", Value: ptr(0.25)}},
			budgetRemaining+sel, "remaining")
		remaining.Description = "Share of the error budget for the SLO period still unspent. Negative means the SLO is breached."
		remaining.FieldConfig.Defaults.Decimals = 1
		remaining.Options = statOptions
		add(remaining)

		// The SLI over the windows of the fastest page alert (5m and 1h).
		fast := policies[0].pairs[0]
		sliTS := newPanel("timeseries", "SLI", gridPos{H: 8, W: 10, X: 4, Y: y + 1}, "percentunit",
			[]step{{Color: "red"}, {Color: "green", Value: ptr(slo.Objective / 100)}},
			"1 - "+ratioMetric(fast.short)+sel, spec.FormatDuration(fast.short),
			"1 - "+ratioMetric(fast.long)+sel, spec.FormatDuration(fast.long))
		sliTS.Description = "Share of good events. The dashed line is the objective."
		sliTS.FieldConfig.Defaults.Custom = timeseriesCustom
		sliTS.Options = timeseriesOptions
		add(sliTS)

		// Burn rate over each alert's long window, with a dashed line at each
		// alert threshold: red pages, orange tickets.
		steps := []step{{Color: "green"}}
		var queries []string
		for _, p := range policies {
			color := "orange"
			if p.severity == spec.Page {
				color = "red"
			}
			for _, w := range p.pairs {
				steps = append(steps, step{Color: color, Value: ptr(burnRate(w.budgetSpent, slo.Period(), w.long))})
				queries = append(queries, ratioMetric(w.long)+sel+" / "+budget, spec.FormatDuration(w.long))
			}
		}
		slices.SortStableFunc(steps[1:], func(a, b step) int { return cmp.Compare(*a.Value, *b.Value) })
		burn := newPanel("timeseries", "Burn rate", gridPos{H: 8, W: 10, X: 14, Y: y + 1}, "suffix:x", steps, queries...)
		burn.Description = "Error rate divided by the error budget: 1x spends exactly the budget over the SLO period. Dashed lines are alert thresholds."
		burn.FieldConfig.Defaults.Custom = timeseriesCustom
		burn.Options = timeseriesOptions
		add(burn)
	}
	b, err := json.MarshalIndent(d, "", "  ")
	return append(b, '\n'), err
}

// newPanel returns a panel querying Prometheus. queries alternates PromQL
// expressions and their legends.
func newPanel(typ, title string, pos gridPos, unit string, steps []step, queries ...string) panel {
	color := "palette-classic"
	if typ == "stat" {
		color = "thresholds"
	}
	p := panel{
		Type: typ, Title: title, GridPos: pos, Datasource: prom,
		FieldConfig: &fieldConfig{
			Defaults: fieldDefaults{
				Unit:       unit,
				Color:      map[string]string{"mode": color},
				Thresholds: thresholds{Mode: "absolute", Steps: steps},
			},
			Overrides: []any{},
		},
	}
	for i := 0; i+1 < len(queries); i += 2 {
		p.Targets = append(p.Targets, target{
			RefID: string(rune('A' + i/2)), Expr: queries[i], LegendFormat: queries[i+1], Datasource: prom,
		})
	}
	return p
}

// ptr returns a pointer to f, rounded like num so the JSON stays readable.
func ptr(f float64) *float64 {
	f, _ = strconv.ParseFloat(num(f), 64)
	return &f
}
