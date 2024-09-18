// Package spec defines the slogen SLO spec format. It loads and validates spec
// files, reporting problems as "file:line: field: message".
package spec

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"time"

	"gopkg.in/yaml.v3"
)

// Labels slogen puts on every recorded series to identify its SLO. They are
// reserved: specs cannot set them.
const (
	LabelService = "slo_service"
	LabelSLO     = "slo_name"
)

// Alert severities. Each is also the default "severity" label of its alert.
const (
	Page   = "page"
	Ticket = "ticket"
)

const (
	day = 24 * time.Hour
	// DefaultWindow is the SLO period used when a spec sets no window.
	DefaultWindow = 30 * day
	// MinWindow keeps the SLO period well above the longest (3d) alert window.
	MinWindow = 7 * day
)

// Service is the content of one spec file: a service and its SLOs.
type Service struct {
	Service string            `yaml:"service"`
	Labels  map[string]string `yaml:"labels"` // added to every SLO of the service
	SLOs    []SLO             `yaml:"slos"`

	// File is the path the spec was read from.
	File string     `yaml:"-"`
	root *yaml.Node // parsed document, maps field paths to line numbers
}

// SLO is one service level objective.
type SLO struct {
	Name        string            `yaml:"name"`
	Description string            `yaml:"description"`
	Objective   float64           `yaml:"objective"` // percent of good events, e.g. 99.9
	Window      string            `yaml:"window"`    // SLO period, e.g. "30d"; see Period
	SLI         SLI               `yaml:"sli"`
	Labels      map[string]string `yaml:"labels"`
	Alerting    Alerting          `yaml:"alerting"`
}

// SLI is the service level indicator: the ratio of good (or bad) events to all
// events, as PromQL queries. Each query contains the {{.window}} placeholder,
// which is replaced by a range such as "5m". Set Total and one of Good/Errors.
type SLI struct {
	Good   string `yaml:"good"`
	Errors string `yaml:"errors"`
	Total  string `yaml:"total"`
}

