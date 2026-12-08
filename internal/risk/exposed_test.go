package risk

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dfedoryshchev/warpmap/internal/covreport"
	"github.com/dfedoryshchev/warpmap/internal/graph"
	"github.com/dfedoryshchev/warpmap/internal/metrics"
)

func ran(lines ...int) covreport.File {
	f := covreport.File{Lines: map[int]int{}}
	for i, n := range lines {
		f.Lines[i+1] = n
	}
	return f
}

func TestHotUncoveredSkipsTheHotspotsEveryLineOfWhichRan(t *testing.T) {
	ranked := []metrics.Hotspot{
		{File: p("src/a.ts"), Score: 1, Churn: 9},
		{File: p("src/b.ts"), Score: 0.5, Churn: 4},
		{File: p("src/c.ts"), Score: 0.25, Churn: 0},
		{File: p("src/d.ts"), Score: 0.1, Churn: 1},
	}
	src := Source{Ran: map[string]covreport.File{
		p("src/a.ts"): ran(1, 1, 1),
		p("src/b.ts"): ran(1, 0, 0),
		p("src/c.ts"): ran(0),
	}}
	got := HotUncovered(ranked, src)
	if len(got) != 1 {
		t.Fatalf("hot list %+v, want src/b.ts alone", got)
	}
	h := got[0]
	if filepath.ToSlash(h.File) != "src/b.ts" || h.Rank != 2 || h.Churn != 4 || h.Counts.Lines != 3 || h.Counts.LinesHit != 1 {
		t.Fatalf("hot row %+v, want src/b.ts at rank 2 with 1 of 3 lines run", h)
	}
	if r := strings.Join(covreport.Ranges(h.Uncovered), ","); r != "2-3" {
		t.Fatalf("uncovered %q, want 2-3", r)
	}
}

func TestHotUncoveredReadsTheImportEdgeWithNoReport(t *testing.T) {
	ranked := []metrics.Hotspot{{File: p("src/a.ts"), Churn: 2}, {File: p("src/b.ts"), Churn: 1}}
	got := HotUncovered(ranked, Source{Untested: map[string]bool{p("src/b.ts"): true}})
	if len(got) != 1 || filepath.ToSlash(got[0].File) != "src/b.ts" || got[0].Rank != 2 || got[0].Uncovered != nil {
		t.Fatalf("structural hot list %+v, want src/b.ts at rank 2 with no line data", got)
	}
}

// core.ts has three shipped dependents and every line ran; leaf.ts has two and
// a line that never ran; x.ts never ran but nothing depends on it, and only a
// test depends on w.ts.
func TestWideUncoveredLeavesOutAWideFileEveryLineOfWhichRan(t *testing.T) {
	g := graph.Graph{
		Files: []string{p("src/core.ts"), p("src/leaf.ts"), p("src/x.ts"), p("src/y.ts"), p("src/z.ts"), p("src/w.ts"), p("src/w.test.ts")},
		Edges: []graph.Edge{
			{From: p("src/x.ts"), To: p("src/core.ts")},
			{From: p("src/y.ts"), To: p("src/core.ts")},
			{From: p("src/z.ts"), To: p("src/core.ts")},
			{From: p("src/x.ts"), To: p("src/leaf.ts")},
			{From: p("src/w.test.ts"), To: p("src/w.ts")},
			{From: p("src/w.ts"), To: p("src/leaf.ts")},
		},
	}
	src := Source{Ran: map[string]covreport.File{
		p("src/core.ts"): ran(1, 1),
		p("src/leaf.ts"): ran(1, 0),
		p("src/x.ts"):    ran(0, 0),
		p("src/w.ts"):    ran(0),
	}}
	got := WideUncovered(".", g, src)
	if len(got) != 1 || filepath.ToSlash(got[0].File) != "src/leaf.ts" || got[0].Shipped != 2 {
		t.Fatalf("wide list %+v, want src/leaf.ts alone with 2 shipped dependents (w.ts has only a test)", got)
	}
}

func TestWideUncoveredRanksOnShippedDependentsAlone(t *testing.T) {
	g := graph.Graph{
		Files: []string{p("src/a.ts"), p("src/b.ts"), p("src/m.ts"), p("src/n.ts"), p("src/o.ts")},
		Edges: []graph.Edge{
			{From: p("src/m.ts"), To: p("src/a.ts")},
			{From: p("src/m.ts"), To: p("src/b.ts")},
			{From: p("src/n.ts"), To: p("src/b.ts")},
			{From: p("src/o.ts"), To: p("src/b.ts")},
		},
	}
	src := Source{Ran: map[string]covreport.File{
		p("src/a.ts"): ran(0, 0, 0, 0, 0, 0, 0, 0, 0, 1),
		p("src/b.ts"): ran(1, 1, 1, 1, 1, 1, 1, 1, 1, 0),
	}}
	got := WideUncovered(".", g, src)
	if len(got) < 2 || filepath.ToSlash(got[0].File) != "src/b.ts" || got[0].Shipped != 3 || filepath.ToSlash(got[1].File) != "src/a.ts" {
		t.Fatalf("wide list %+v, want src/b.ts (3 dependents, 90%% run) ahead of src/a.ts (1, 10%%)", got)
	}
}
