package risk

import (
	"sort"

	"github.com/dfedoryshchev/warpmap/internal/coverage"
	"github.com/dfedoryshchev/warpmap/internal/covreport"
	"github.com/dfedoryshchev/warpmap/internal/graph"
	"github.com/dfedoryshchev/warpmap/internal/metrics"
	"github.com/dfedoryshchev/warpmap/internal/trace"
)

// Source is what the hot and wide lists count as untested: the lines a
// coverage report says never ran, the report joined onto the walked files, or
// with no report the files no test imports. A list reads one, never both.
type Source struct {
	Ran      map[string]covreport.File
	Untested map[string]bool
}

// Structural reports whether the source is the import edge.
func (s Source) Structural() bool { return s.Ran == nil }

// exposed says whether f belongs on a list, with its counts and the lines that
// never ran; both stay empty from the import edge. A file the report leaves out
// has no lines to name and is not listed.
func (s Source) exposed(f string) (covreport.Counts, []int, bool) {
	if s.Ran == nil {
		return covreport.Counts{}, nil, s.Untested[f]
	}
	cf, ok := s.Ran[f]
	if !ok {
		return covreport.Counts{}, nil, false
	}
	uncovered := cf.Uncovered()
	return cf.Counts(), uncovered, len(uncovered) > 0
}

// Exposed is a file on one of the lists, with what the source says of it.
type Exposed struct {
	File      string
	Counts    covreport.Counts
	Uncovered []int
}

// Hot is a hotspot with lines no test ran, and its rank in the ranking, from 1.
type Hot struct {
	Exposed
	Rank       int
	Score      float64
	Churn      int
	Complexity int
}

// HotUncovered keeps, in ranking order, the hotspots with churn in the window
// that the source counts as untested.
func HotUncovered(ranked []metrics.Hotspot, s Source) []Hot {
	var out []Hot
	for i, h := range ranked {
		if h.Churn == 0 {
			continue
		}
		counts, uncovered, ok := s.exposed(h.File)
		if !ok {
			continue
		}
		out = append(out, Hot{Exposed{h.File, counts, uncovered}, i + 1, h.Score, h.Churn, h.Complexity})
	}
	return out
}

// Wide is a file shipped files depend on with lines no test ran.
type Wide struct {
	Exposed
	Shipped int
}

// WideUncovered lists the shipped files of g that at least one shipped file
// depends on, directly or through others, and that the source counts as
// untested: the most shipped dependents first, then the most lines that never
// ran, then by path.
func WideUncovered(dir string, g graph.Graph, s Source) []Wide {
	var out []Wide
	for _, f := range g.Files {
		if coverage.IsTest(relTo(dir, f)) {
			continue
		}
		counts, uncovered, ok := s.exposed(f)
		if !ok {
			continue
		}
		shipped, _ := trace.Split(dir, trace.BlastRadius(g, f, 0))
		if len(shipped) == 0 {
			continue
		}
		out = append(out, Wide{Exposed{f, counts, uncovered}, len(shipped)})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Shipped != b.Shipped {
			return a.Shipped > b.Shipped
		}
		if len(a.Uncovered) != len(b.Uncovered) {
			return len(a.Uncovered) > len(b.Uncovered)
		}
		return a.File < b.File
	})
	return out
}
