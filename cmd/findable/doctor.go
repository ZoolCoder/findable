package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/zoolcoder/findable/internal/config"
	"github.com/zoolcoder/findable/internal/engine"
	"github.com/zoolcoder/toolshell/doctor"
	"github.com/zoolcoder/toolshell/plan"
)

// runDoctor checks the install: the binary on PATH, the config, and that
// every target's live state can be read.
func runDoctor(args []string, _ io.Reader, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage()) }
	path := flags.String("config", "", "config file")
	asJSON := flags.Bool("json", false, "machine-readable report")
	if err := flags.Parse(args); err != nil {
		return err
	}
	*path = findConfig(*path)

	r := doctor.New(version)
	r.AddCheck(doctor.Binary(name))
	cfg, err := config.Load(*path, nil)
	if err != nil {
		r.Add("config", doctor.Fail, plan.Line(err.Error()))
	} else {
		r.Add("config", doctor.OK, plan.Line(fmt.Sprintf("%s, %d target(s)", *path, len(cfg.Targets))))
		eng, err := engine.New(cfg, engine.Default(), nil)
		if err != nil {
			r.Add("targets", doctor.Fail, plan.Line(err.Error()))
		} else {
			ctx, stop := interruptible()
			defer stop()
			for _, st := range eng.Status(ctx) {
				if st.Error != "" {
					r.Add("target "+plan.Line(st.Target), doctor.Fail, plan.Line(st.Error))
				} else {
					r.Add("target "+plan.Line(st.Target), doctor.OK, plan.Line(st.Summary))
				}
			}
		}
	}
	return r.Write(stdout, *asJSON)
}

// writeJSON writes v as indented JSON with the characters that steer a
// terminal escaped: audit and status carry text from crawled pages.
func writeJSON(w io.Writer, v any) error { return plan.WriteIndented(w, v) }
