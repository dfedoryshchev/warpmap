package metrics

import (
	"path/filepath"
	"sort"

	"github.com/dfedoryshchev/warpmap/internal/coverage"
)

type Hotspot struct {
	File       string
	Churn      int
	Complexity int
	LOC        int
	Score      float64
}

// Hotspots ranks files by normalized churn x complexity: the files that change
// often AND are hard to change. files are absolute paths; churn is keyed relative
// to repoDir with forward slashes (as ProjectChurn reads it), so each is relativized
// and slash-normalized before the lookup - on Windows filepath.Rel yields backslashes,
// which never matched git's keys and silently zeroed every churn count.
//
// Test files are dropped before the normalisation, not after: a suite churns with
// the code it covers and is often longer, so it would set the scale for the rest.
//
// When no file has churn - no git, or nothing in the window - the score is the
// complexity share alone; multiplying by zero would leave every file at 0 in
// walk order.
func Hotspots(repoDir string, files []string, churn Churn) []Hotspot {
	return rank(repoDir, shipped(repoDir, files), churn, func(f string) (int, int) {
		cx, _ := FileComplexity(f)
		return cx.Score, cx.LOC
	})
}

func shipped(repoDir string, files []string) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		rel, _ := filepath.Rel(repoDir, f)
		if !coverage.IsTest(rel) {
			out = append(out, f)
		}
	}
	return out
}

func rank(repoDir string, files []string, churn Churn, measure func(string) (cx, loc int)) []Hotspot {
	rows := make([]Hotspot, 0, len(files))
	for _, f := range files {
		rel, _ := filepath.Rel(repoDir, f)
		cx, loc := measure(f)
		rows = append(rows, Hotspot{File: f, Churn: churn[filepath.ToSlash(rel)], Complexity: cx, LOC: loc})
	}
	return Rescale(rows)
}

// Rescale scores rows against the busiest and most complex among them alone, and
// ranks them. Over one package of a monorepo it gives the package its own scale,
// where the project-wide one would let the busiest package push its files to zero.
func Rescale(rows []Hotspot) []Hotspot {
	rows = append([]Hotspot(nil), rows...)
	maxChurn, maxCx := 0, 1
	for _, r := range rows {
		maxChurn = max(maxChurn, r.Churn)
		maxCx = max(maxCx, r.Complexity)
	}
	for i := range rows {
		share := 1.0
		if maxChurn > 0 {
			share = float64(rows[i].Churn) / float64(maxChurn)
		}
		rows[i].Score = share * (float64(rows[i].Complexity) / float64(maxCx))
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Score > rows[j].Score })
	return rows
}
