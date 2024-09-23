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

// Alerting configures the burn-rate alerts of an SLO.
type Alerting struct {
	Name       string `yaml:"name"` // alert name; see Service.AlertName
	RunbookURL string `yaml:"runbook_url"`
	Page       Route  `yaml:"page"`
	Ticket     Route  `yaml:"ticket"`
}

// Route holds the labels Alertmanager uses to route an alert.
type Route struct {
	Labels map[string]string `yaml:"labels"`
}

// Load reads and validates the spec at path: a file, or a directory searched
// recursively for *.yaml and *.yml files. It reports every problem found
// across all files, and returns no services if there is any.
func Load(path string) ([]*Service, error) {
	files, err := specFiles(path)
	if err != nil {
		return nil, err
	}
	var (
		svcs []*Service
		errs []error
		seen = map[string]*Service{}
	)
	for _, f := range files {
		s, err := LoadFile(f)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if prev, ok := seen[s.Service]; ok {
			errs = append(errs, s.errorf([]any{"service"}, "%q is already defined in %s", s.Service, prev.File))
			continue
		}
		seen[s.Service] = s
		svcs = append(svcs, s)
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return svcs, nil
}

func specFiles(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{path}, nil
	}
	var files []string
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ext := filepath.Ext(p); !d.IsDir() && (ext == ".yaml" || ext == ".yml") {
			files = append(files, p)
		}
		return nil
	})
	if err == nil && len(files) == 0 {
		err = fmt.Errorf("%s: no *.yaml or *.yml spec files found", path)
	}
	return files, err
}

// LoadFile reads and validates a single spec file.
func LoadFile(path string) (*Service, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(path, data)
}

// Parse decodes and validates a spec. file is only used in error messages.
func Parse(file string, data []byte) (*Service, error) {
	// Decode twice: into a node tree for line numbers, and strictly into the
	// struct so that misspelled fields are errors rather than ignored.
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, decodeError(file, err)
	}
	if root.Kind == 0 {
		return nil, fmt.Errorf("%s: file is empty", file)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	s := &Service{File: file, root: &root}
	if err := dec.Decode(s); err != nil {
		return nil, decodeError(file, err)
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: multiple YAML documents per file are not supported", file)
	}
	if err := s.validate(); err != nil {
		return nil, err
	}
	return s, nil
}

var (
	yamlLineRE     = regexp.MustCompile(`^(?:yaml: )?line (\d+): `)
	unknownFieldRE = regexp.MustCompile(`field (\S+) not found in type \S+`)
)

// decodeError rewrites yaml.v3 errors as "file:line: message".
func decodeError(file string, err error) error {
	msgs := []string{err.Error()}
	var te *yaml.TypeError
	if errors.As(err, &te) {
		msgs = te.Errors
	}
	errs := make([]error, len(msgs))
	for i, m := range msgs {
		m = unknownFieldRE.ReplaceAllString(m, `unknown field "$1"`)
		if loc := yamlLineRE.FindStringSubmatch(m); loc != nil {
			m = file + ":" + loc[1] + ": " + m[len(loc[0]):]
		} else {
			m = file + ": " + strings.TrimPrefix(m, "yaml: ")
		}
		errs[i] = errors.New(m)
	}
	return errors.Join(errs...)
}

// Period returns the SLO window as a duration: DefaultWindow if unset, 0 if
// invalid (which validation reports).
func (s *SLO) Period() time.Duration {
	if s.Window == "" {
		return DefaultWindow
	}
	d, _ := ParseDuration(s.Window)
	return d
}

// ErrorBudget is the fraction of events allowed to be bad, e.g. 0.001 for 99.9.
func (s *SLO) ErrorBudget() float64 {
	return (100 - s.Objective) / 100
}

// SeriesLabels returns the labels of every series recorded for slo: service
// labels, then SLO labels, then the reserved identifying labels.
func (s *Service) SeriesLabels(slo *SLO) map[string]string {
	ls := map[string]string{}
	maps.Copy(ls, s.Labels)
	maps.Copy(ls, slo.Labels)
	ls[LabelService] = s.Service
	ls[LabelSLO] = slo.Name
	return ls
}

// AlertName returns the configured alert name of slo, or one derived from the
// service and SLO names, e.g. "CheckoutApiAvailabilityErrorBudgetBurn".
func (s *Service) AlertName(slo *SLO) string {
	if slo.Alerting.Name != "" {
		return slo.Alerting.Name
	}
	return camel(s.Service) + camel(slo.Name) + "ErrorBudgetBurn"
}

func camel(s string) string {
	var b strings.Builder
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' }) {
		b.WriteString(strings.ToUpper(w[:1]) + w[1:])
	}
	return b.String()
}

// RouteLabels returns the labels of the alert with the given severity (Page
// or Ticket): {"severity": severity}, overridden by the spec's route labels.
func (a Alerting) RouteLabels(severity string) map[string]string {
	route := a.Page
	if severity == Ticket {
		route = a.Ticket
	}
	ls := map[string]string{"severity": severity}
	maps.Copy(ls, route.Labels)
	return ls
}

// Render replaces {{.window}} in an SLI query with window, e.g. "5m".
func Render(query string, window time.Duration) (string, error) {
	t, err := template.New("query").Option("missingkey=error").Parse(query)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := t.Execute(&b, map[string]string{"window": FormatDuration(window)}); err != nil {
		return "", err
	}
	return strings.TrimSpace(b.String()), nil
}

var durationRE = regexp.MustCompile(`^([1-9][0-9]{0,4})([mhdw])$`)

var units = map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": day, "w": 7 * day}

// ParseDuration parses a Prometheus-style duration with a single unit
// ("30m", "6h", "28d", "4w").
func ParseDuration(s string) (time.Duration, error) {
	m := durationRE.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("invalid duration %q: want a whole number and one unit of m, h, d or w, e.g. 30d", s)
	}
	n, _ := strconv.Atoi(m[1]) // at most 5 digits, cannot fail
	return time.Duration(n) * units[m[2]], nil
}

// FormatDuration formats d in the largest of d, h or m that divides it
// evenly, as Prometheus expects in range selectors ("1d", "30m").
func FormatDuration(d time.Duration) string {
	for _, u := range []string{"d", "h", "m"} {
		if d%units[u] == 0 {
			return strconv.FormatInt(int64(d/units[u]), 10) + u
		}
	}
	return d.String()
}
