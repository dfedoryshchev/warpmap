package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dfedoryshchev/warpmap/internal/hazard"
	"github.com/dfedoryshchev/warpmap/internal/metrics"
)

func agentsCmd(args []string) int {
	fset := flag.NewFlagSet("agents", flag.ExitOnError)
	top := fset.Int("n", 5, "how many hotspots to list")
	out := fset.String("o", "", "write the block into this file, replacing only its marked block")
	months := monthsFlag(fset)
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap agents <dir> [-n N] [-o AGENTS.md]  (the risk map as agent instructions)")
		return 2
	}
	ranked := rankedFiles(dir)
	commits, window := metrics.ProjectCommits(dir, ranked, months.since())
	hs, _ := rankHotspots(dir, ranked, metrics.ChurnOf(commits))
	fmt.Fprintln(os.Stderr, window.Note(hs))
	block := assessHazards(dir, hs, commits, window, ranked).Block(*top)
	if *out == "" {
		fmt.Print(block)
		return 0
	}
	existing, err := os.ReadFile(*out)
	if err != nil && !os.IsNotExist(err) {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	next, err := hazard.Splice(string(existing), block)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v; left untouched\n", *out, err)
		return 1
	}
	if err := os.WriteFile(*out, []byte(next), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if filepath.Base(*out) == "AGENTS.md" {
		if by := hazard.ShadowedAbove(filepath.Dir(*out)); by != "" {
			fmt.Fprintf(os.Stderr, "%s sits beside %s, so Claude Code will not see the block by default; an @AGENTS.md line in CLAUDE.md fixes it (warpmap does not edit CLAUDE.md)\n", *out, by)
		}
	}
	return 0
}
