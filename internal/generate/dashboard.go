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

