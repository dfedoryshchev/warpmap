package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/coverage"
	"github.com/dfedoryshchev/warpmap/internal/covreport"
	"github.com/dfedoryshchev/warpmap/internal/graph"
)

// badge is the endpoint document shields.io renders: schemaVersion 1 with a
// label, a message and a colour.
type badge struct {
	SchemaVersion int    `json:"schemaVersion"`
	Label         string `json:"label"`
	Message       string `json:"message"`
	Color         string `json:"color"`
}

// badgeFor turns the untested count into the badge. The colour follows the
// share of source files with no test: none brightgreen, up to 10% green, up to
// 25% yellow, up to 75% orange, above that red.
func badgeFor(untested, of int) badge {
	b := badge{SchemaVersion: 1, Label: "untested"}
	if of == 0 {
		b.Message, b.Color = "no source files", "lightgrey"
		return b
	}
	b.Message = fmt.Sprintf("%d of %d (%.0f%%)", untested, of, 100*float64(untested)/float64(of))
	switch pct := untested * 100; {
	case untested == 0:
		b.Color = "brightgreen"
	case pct <= of*10:
		b.Color = "green"
	case pct <= of*25:
		b.Color = "yellow"
	case pct <= of*75:
		b.Color = "orange"
	default:
		b.Color = "red"
	}
	return b
}

func badgeCmd(args []string) int {
	fset := flag.NewFlagSet("badge", flag.ExitOnError)
	out := fset.String("o", "", "write to a file instead of stdout")
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap badge <dir> [-o FILE]  (a shields.io endpoint json: the share of source files no test runs)")
		return 2
	}
	files := sourceFiles(dir)
	ran, _, note := covreport.Tested(dir, files)
	fmt.Fprintln(os.Stderr, note)
	g := graph.Build(files)
	untested, _ := coverage.Split(dir, g, ran)
	of := 0
	for _, f := range g.Files {
		if !coverage.IsTest(rel(dir, f)) {
			of++
		}
	}
	var sb strings.Builder
	if err := writeJSON(&sb, badgeFor(len(untested), of)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if *out == "" {
		fmt.Print(sb.String())
		return 0
	}
	if err := os.WriteFile(*out, []byte(sb.String()), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
