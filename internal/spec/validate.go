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

