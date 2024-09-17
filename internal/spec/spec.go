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

