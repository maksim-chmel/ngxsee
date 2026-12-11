//go:build linux

package main

import (
	"errors"
	"flag"
	"strings"
	"testing"
)

func TestParseArgs(t *testing.T) {
	o, err := parseArgs(nil)
	if err != nil || o.path != defaultConfig || o.status {
		t.Fatalf("defaults: %+v %v", o, err)
	}
	o, err = parseArgs([]string{"--json", "/srv/nginx"})
	if err != nil || !o.json || !o.status || o.path != "/srv/nginx" {
		t.Fatalf("--json implies --status: %+v %v", o, err)
	}
	bad := map[string][]string{
		"flag after the path": {"/etc/nginx", "--json"},
		"two paths":           {"a", "b"},
		"unknown flag":        {"-x"},
		"manage is not there": {"--manage"},
	}
	for name, args := range bad {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	for _, h := range []string{"-h", "--help"} {
		if _, err := parseArgs([]string{h}); !errors.Is(err, flag.ErrHelp) {
			t.Errorf("%s must ask for help, got %v", h, err)
		}
	}
}

// The help text is written by hand, so it must not drift from the flags.
func TestHelpMentionsEveryFlag(t *testing.T) {
	var o options
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	fs.BoolVar(&o.status, "status", false, "")
	fs.BoolVar(&o.json, "json", false, "")
	fs.BoolVar(&o.version, "version", false, "")
	fs.VisitAll(func(f *flag.Flag) {
		if !strings.Contains(usageText, "--"+f.Name) {
			t.Errorf("--%s is not in the help", f.Name)
		}
	})
	for _, l := range strings.Split(usageText, "\n") {
		if len(l) > 90 {
			t.Errorf("help line is too long: %q", l)
		}
	}
	if !strings.Contains(usageText, "Exit status") {
		t.Error("the help must list exit codes")
	}
}
