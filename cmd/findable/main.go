// Command findable audits a website for search and AI search: audit lists
// every finding with its fix, plan adds the files it can write (the robots.txt
// AI crawler block and llms.txt), apply writes them and verifies.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/zoolcoder/findable/internal/config"
	"github.com/zoolcoder/findable/internal/engine"
	"github.com/zoolcoder/toolshell/plan"
	"github.com/zoolcoder/toolshell/xdg"
)

const (
	name      = "findable"
	envConfig = "FINDABLE_CONFIG"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// command is one subcommand: the same signature as runCLI, so a command is
// testable without a process.
type command func(args []string, stdin io.Reader, stdout, stderr io.Writer) error

// optional holds the commands that live in their own files (ui.go, mcp.go)
// and register themselves, so a project can delete one without editing this
// file. optionalUsage is their lines of the usage text.
var (
	optional      = map[string]command{}
	optionalUsage []string
)

const usageHead = name + ` audits a website for search and AI search, from findable.yaml.

Usage:
  ` + name + ` plan     [flags]        files to write, and every finding as MANUAL (default)
  ` + name + ` apply    [flags] [file] write the files; with a saved plan, exactly those
  ` + name + ` status   [flags]        pages and findings per target
  ` + name + ` validate [flags]        check the config offline
  ` + name + ` doctor   [-json]        install health: binary, config, targets
`

const usageTail = `  ` + name + ` version

Exit codes:
  0  nothing to do, or the apply converged and was verified
  1  something failed
  2  with -exit-code: changes are outstanding; audit: an error finding
  3  with -exit-code: nothing left but MANUAL items

Flags:
  -config string   config file, or "-" for standard input; default: $` + envConfig + `,
                   then ./` + name + `.yaml, then $XDG_CONFIG_HOME/` + name + `/` + name + `.yaml
                   ($XDG_CONFIG_HOME defaults to ~/.config)
  -target value    limit to this target; repeat for several
  -yes             skip the confirmation prompt for deletions
  -exit-code       plan: exit 2 for changes, 3 for manual-only
  -json            audit, plan, status and doctor: machine-readable
  -out string      plan: save the plan, to apply exactly what you reviewed
`

func usage() string {
	return usageHead + strings.Join(optionalUsage, "") + usageTail
}

func main() {
	err := runCLI(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	code := exitCode(err)
	if code == 1 {
		fmt.Fprintln(os.Stderr, "error:", plan.Clean(err.Error()))
	}
	os.Exit(code)
}

// exitCode is plan.ExitCode plus audit's: 2 for an error finding.
func exitCode(err error) int {
	if errors.Is(err, errFindings) {
		return 2
	}
	return plan.ExitCode(err)
}

// interruptible is ctx cancelled by the first Ctrl-C, so an apply stops
// between actions; a second Ctrl-C kills the process.
func interruptible() (context.Context, context.CancelFunc) {
	ctx, stop := plan.Interruptible(context.Background())
	context.AfterFunc(ctx, stop)
	return ctx, stop
}

type targetList []string

func (t *targetList) String() string { return strings.Join(*t, ",") }
func (t *targetList) Set(v string) error {
	*t = append(*t, v)
	return nil
}

func isCommand(word string) bool {
	switch word {
	case "version", "help", "doctor", "plan", "apply", "status", "validate":
		return true
	}
	_, ok := optional[word]
	return ok
}

// runStatus prints every row, then fails when a target could not be read, as
// audit does.
func runStatus(ctx context.Context, eng *engine.Engine, asJSON bool, stdout io.Writer) error {
	rows := eng.Status(ctx)
	if err := writeStatus(stdout, rows, asJSON); err != nil {
		return err
	}
	for _, r := range rows {
		if r.Error != "" {
			return fmt.Errorf("target %s: %s", r.Target, plan.Line(r.Error))
		}
	}
	return nil
}

// runCLI is main without the process, so tests drive the CLI as a shell would.
func runCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := "plan"
	defaulted := len(args) == 0 || strings.HasPrefix(args[0], "-")
	if !defaulted {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "version":
		_, err := fmt.Fprintln(stdout, version)
		return err
	case "help":
		_, err := fmt.Fprint(stdout, usage())
		return err
	case "doctor":
		return runDoctor(args, stdin, stdout, stderr)
	case "plan", "apply", "status", "validate":
	default:
		if run, ok := optional[cmd]; ok {
			return run(args, stdin, stdout, stderr)
		}
		fmt.Fprint(stderr, usage())
		return fmt.Errorf("unknown command %q", plan.Line(cmd))
	}

	flags := flag.NewFlagSet(cmd, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage()) }
	path := flags.String("config", "", "config file")
	yes := flags.Bool("yes", false, "skip the deletion prompt")
	exitCode := flags.Bool("exit-code", false, "exit 2 for changes, 3 for manual-only")
	asJSON := flags.Bool("json", false, "machine-readable output")
	out := flags.String("out", "", "save the plan to this file")
	var targets targetList
	flags.Var(&targets, "target", "limit to this target")
	if err := flags.Parse(args); err != nil {
		return err // exitCode maps -h to 0
	}
	if defaulted && isCommand(flags.Arg(0)) {
		return fmt.Errorf("put the command first: %s %s [flags], not flags before %s", name, flags.Arg(0), flags.Arg(0))
	}
	*path = findConfig(*path)

	cfg, err := config.Load(*path, stdin)
	if err != nil {
		return err
	}
	if cmd == "validate" {
		_, err := fmt.Fprintf(stdout, "%s: %d target(s), valid\n", *path, len(cfg.Targets))
		return err
	}

	// A saved plan is re-planned for the targets it was made for, so a bare
	// `apply file` checks the plan that was reviewed and not a bigger one.
	var saved *plan.Saved
	if file := flags.Arg(0); cmd == "apply" && file != "" {
		s, err := plan.ReadSaved(file)
		if err != nil {
			return err
		}
		if targets, err = s.Scope(targets); err != nil {
			return err
		}
		saved = &s
	}

	eng, err := engine.New(cfg, engine.Default(), targets)
	if err != nil {
		return err
	}
	ctx, stop := interruptible()
	defer stop()

	if cmd == "status" {
		return runStatus(ctx, eng, *asJSON, stdout)
	}

	p, err := eng.Plan(ctx)
	if err != nil {
		return err
	}
	if cmd == "plan" {
		return plan.RunPlan(p, plan.PlanOptions{JSON: *asJSON, Out: *out, Targets: targets, ExitCode: *exitCode,
			ApplyCmd: name + " apply"}, stdout, stderr)
	}
	return plan.RunApply(ctx, p, plan.ApplyOptions{Saved: saved, Yes: *yes, StdinConfig: *path == "-"},
		eng.Apply, stdin, stdout)
}

func writeStatus(w io.Writer, rows []engine.TargetStatus, asJSON bool) error {
	if asJSON {
		return writeJSON(w, rows)
	}
	width := 0
	for _, r := range rows {
		width = max(width, len(r.Target))
	}
	for _, r := range rows {
		line := plan.Line(r.Summary)
		if r.Error != "" {
			line = "error: " + plan.Line(r.Error)
		}
		if _, err := fmt.Fprintf(w, "%-*s  %s\n", width, plan.Line(r.Target), line); err != nil {
			return err
		}
	}
	return nil
}

// findConfig picks the config: the flag, the environment, the working
// directory, then the user's config directory ($XDG_CONFIG_HOME or
// ~/.config on every platform, not ~/Library on macOS).
func findConfig(flagValue string) string {
	path, source := xdg.FindConfig(name, envConfig, flagValue)
	// With no home, xdg falls back to the shared temp directory, where
	// another user could plant a config; the working directory is the user's.
	if home, err := os.UserHomeDir(); source == xdg.FromDefault && (err != nil || home == "") &&
		!filepath.IsAbs(os.Getenv("XDG_CONFIG_HOME")) {
		return name + ".yaml"
	}
	return path
}
