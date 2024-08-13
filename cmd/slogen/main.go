// Command slogen turns SLO specs written in YAML into Prometheus recording and
// alerting rules and Grafana dashboards.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/mohamedaminehamdi/slo-as-code/internal/generate"
	"github.com/mohamedaminehamdi/slo-as-code/internal/spec"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `slogen turns SLO specs into Prometheus rules and Grafana dashboards.

Usage:
  slogen validate -f <file|dir>              check specs and report every problem
  slogen generate -f <file|dir> [-o <dir>]   write <dir>/rules/*.yaml and <dir>/dashboards/*.json
  slogen version

