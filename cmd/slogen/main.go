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

Exit status is 1 if a spec is invalid and 2 on usage errors.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	cmd, args := args[0], args[1:]
	fs := flag.NewFlagSet("slogen "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	in := fs.String("f", "", "spec file or directory (required)")
	var out *string
	switch cmd {
	case "validate":
	case "generate":
		out = fs.String("o", "out", "output directory")
	case "version":
		fmt.Fprintln(stdout, version)
		return 0
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "slogen: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *in == "" || fs.NArg() > 0 {
		fmt.Fprintf(stderr, "slogen %s: -f is required and no positional arguments are accepted\n", cmd)
		fs.Usage()
		return 2
	}

	svcs, err := spec.Load(*in)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if out == nil {
		n := 0
		for _, s := range svcs {
			n += len(s.SLOs)
		}
		fmt.Fprintf(stdout, "ok: %d services, %d SLOs\n", len(svcs), n)
		return 0
	}
	if err := write(svcs, *out, stdout); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// write renders every service before writing anything, so a failure leaves
// the output directory untouched.
func write(svcs []*spec.Service, dir string, stdout io.Writer) error {
	type file struct {
		path string
		data []byte
	}
	var files []file
	for _, s := range svcs {
		rules, err := generate.Rules(s)
		if err != nil {
			return err
		}
		dash, err := generate.Dashboard(s)
		if err != nil {
			return err
		}
		files = append(files,
			file{filepath.Join(dir, "rules", s.Service+".yaml"), rules},
			file{filepath.Join(dir, "dashboards", s.Service+".json"), dash})
	}
	for _, sub := range []string{"rules", "dashboards"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return err
		}
	}
	for _, f := range files {
		if err := os.WriteFile(f.path, f.data, 0o644); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "wrote", f.path)
	}
	return nil
}
