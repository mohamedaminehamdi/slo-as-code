package spec

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// maxNameLen keeps "slo-" + service name within Grafana's 40-character UID limit.
const maxNameLen = 36

var (
	nameRE      = regexp.MustCompile(`^[a-z]([a-z0-9_-]*[a-z0-9])?$`)
	labelNameRE = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

// FieldError is a problem with one field of a spec file.
type FieldError struct {
	File  string
	Line  int
	Field string // e.g. "slos[0].sli.total"
	Msg   string
}

func (e *FieldError) Error() string {
	return fmt.Sprintf("%s:%d: %s: %s", e.File, e.Line, e.Field, e.Msg)
}

type validator struct {
	svc  *Service
	errs []error
}

func (v *validator) errorf(path []any, format string, args ...any) {
	v.errs = append(v.errs, v.svc.errorf(path, format, args...))
}

func (s *Service) validate() error {
	v := &validator{svc: s}
	v.name(s.Service, []any{"service"})
	v.labels(s.Labels, []any{"labels"})
	if len(s.SLOs) == 0 {
		v.errorf([]any{"slos"}, "at least one SLO is required")
	}
	names := map[string]bool{}
	for i := range s.SLOs {
		slo := &s.SLOs[i]
		at := func(field ...any) []any { return append([]any{"slos", i}, field...) }

		v.name(slo.Name, at("name"))
		if names[slo.Name] {
			v.errorf(at("name"), "duplicate SLO name %q", slo.Name)
		}
		names[slo.Name] = true

		switch {
		case slo.Objective == 0:
			v.errorf(at("objective"), "is required: the target percentage of good events, e.g. 99.9")
		case slo.Objective < 0 || slo.Objective >= 100:
			v.errorf(at("objective"), "must be a percentage between 0 and 100 (exclusive), got %v", slo.Objective)
		}

		if slo.Window != "" {
			if _, err := ParseDuration(slo.Window); err != nil {
				v.errorf(at("window"), "%v", err)
			} else if slo.Period() < MinWindow {
				v.errorf(at("window"), "must be at least %s, got %s", FormatDuration(MinWindow), slo.Window)
			}
		}

		v.sli(slo.SLI, at("sli"))
		v.labels(slo.Labels, at("labels"))

		a := slo.Alerting
		if a.Name != "" && !labelNameRE.MatchString(a.Name) {
			v.errorf(at("alerting", "name"), "must match %s, e.g. CheckoutAvailabilityBurn", labelNameRE)
		}
		v.labels(a.Page.Labels, at("alerting", "page", "labels"))
		v.labels(a.Ticket.Labels, at("alerting", "ticket", "labels"))
		if maps.Equal(a.RouteLabels(Page), a.RouteLabels(Ticket)) {
			v.errorf(at("alerting"), "page and ticket labels must differ, or the two alerts cannot be told apart")
		}
	}
	return errors.Join(v.errs...)
}

func (v *validator) name(name string, path []any) {
	switch {
	case name == "":
		v.errorf(path, "is required")
	case len(name) > maxNameLen:
		v.errorf(path, "must be at most %d characters", maxNameLen)
	case !nameRE.MatchString(name):
		v.errorf(path, "must be lowercase letters, digits, '-' or '_', starting with a letter, got %q", name)
	}
}

func (v *validator) sli(s SLI, path []any) {
	switch {
	case s.Good == "" && s.Errors == "":
		v.errorf(path, "set either good or errors, plus total")
	case s.Good != "" && s.Errors != "":
		v.errorf(path, "set only one of good or errors")
	case s.Good != "":
		v.query(s.Good, sub(path, "good"))
	default:
		v.query(s.Errors, sub(path, "errors"))
	}
	if s.Total == "" {
		v.errorf(sub(path, "total"), "is required")
	} else {
		v.query(s.Total, sub(path, "total"))
	}
}

// query checks that q is a valid template that actually uses {{.window}}:
// rendering it with two different windows must give two different queries.
func (v *validator) query(q string, path []any) {
	short, err := Render(q, 5*time.Minute)
	if err != nil {
		v.errorf(path, "invalid template: %v", err)
		return
	}
	if long, _ := Render(q, time.Hour); short == long {
		v.errorf(path, "must use the {{.window}} placeholder as its range, e.g. rate(http_requests_total[{{.window}}])")
	}
}

func (v *validator) labels(ls map[string]string, path []any) {
	keys := make([]string, 0, len(ls))
	for k := range ls {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		switch {
		case !labelNameRE.MatchString(k):
			v.errorf(sub(path, k), "invalid label name: must match %s", labelNameRE)
		case strings.HasPrefix(k, "__") || k == LabelService || k == LabelSLO:
			v.errorf(sub(path, k), "label name is reserved")
		}
	}
}

// sub returns path extended by more, without aliasing path's backing array.
func sub(path []any, more ...any) []any {
	return append(path[:len(path):len(path)], more...)
}

func (s *Service) errorf(path []any, format string, args ...any) error {
	return &FieldError{File: s.File, Line: s.line(path), Field: formatPath(path), Msg: fmt.Sprintf(format, args...)}
}

// line returns the line of the field at path. For a missing field it returns
// the line of its closest existing parent, which is where it should be added.
func (s *Service) line(path []any) int {
	if s.root == nil {
		return 0
	}
	n, line := s.root, s.root.Line
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	for _, seg := range path {
		var next *yaml.Node
		switch seg := seg.(type) {
		case string:
			for i := 0; n.Kind == yaml.MappingNode && i+1 < len(n.Content); i += 2 {
				if n.Content[i].Value == seg {
					next, line = n.Content[i+1], n.Content[i].Line
					break
				}
			}
		case int:
			if n.Kind == yaml.SequenceNode && seg < len(n.Content) {
				next = n.Content[seg]
				line = next.Line
			}
		}
		if next == nil {
			break
		}
		n = next
	}
	return line
}

// formatPath renders a path such as ["slos", 0, "sli"] as "slos[0].sli".
func formatPath(path []any) string {
	var b strings.Builder
	for _, seg := range path {
		if i, ok := seg.(int); ok {
			fmt.Fprintf(&b, "[%d]", i)
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		fmt.Fprint(&b, seg)
	}
	return b.String()
}
