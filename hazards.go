package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/dfedoryshchev/warpmap/internal/covreport"
	"github.com/dfedoryshchev/warpmap/internal/graph"
	"github.com/dfedoryshchev/warpmap/internal/hazard"
	"github.com/dfedoryshchev/warpmap/internal/metrics"
)

// docExt is what the walk keeps to find the instruction files agents read.
var docExt = map[string]bool{".md": true, ".cursorrules": true}

func hazardsCmd(args []string) int {
	fset := flag.NewFlagSet("hazards", flag.ExitOnError)
	asJSON := fset.Bool("json", false, "print the assessment as json")
	months := monthsFlag(fset)
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap hazards <dir>")
		return 2
	}
	ranked := rankedFiles(dir)
	commits, window := metrics.ProjectCommits(dir, ranked, months.since())
	hs, _ := rankHotspots(dir, ranked, metrics.ChurnOf(commits))
	fmt.Fprintln(os.Stderr, window.Note(hs))
	a := assessHazards(dir, hs, commits, window, ranked)
	if *asJSON {
		writeJSON(os.Stdout, a)
		return 0
	}
	fmt.Print(a.Render(false))
	return 0
}

// assessHazards reads what the assessment needs beyond the ranking: the graph,
// what ran under the suite, and the instruction files.
func assessHazards(dir string, hotspots []metrics.Hotspot, commits []metrics.Commit, window metrics.Window, ranked []string) hazard.Assessment {
	files := sourceFiles(dir)
	ran, from, _ := covreport.Tested(dir, files)
	return hazard.Assess(hazard.Input{
		Dir: dir, Hotspots: hotspots, Graph: graph.Build(files), Ran: ran, From: from,
		Commits: commits, Window: window.Span(), Files: ranked, Docs: walk(dir, docExt),
	})
}
