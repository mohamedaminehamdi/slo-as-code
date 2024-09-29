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

