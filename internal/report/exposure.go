package report

import (
	"fmt"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/coverage"
	"github.com/dfedoryshchev/warpmap/internal/covreport"
	"github.com/dfedoryshchev/warpmap/internal/graph"
	"github.com/dfedoryshchev/warpmap/internal/metrics"
	"github.com/dfedoryshchev/warpmap/internal/risk"
)

const topWide = 10

// Exposure is the two lead lists that put a risk ranking beside the code no
// test ran: the top hotspots, and the files the most shipped files depend on.
// From is the coverage report both read, "" when both read the import edge.
type Exposure struct {
	From string
	Hot  []risk.Hot
	Wide []risk.Wide
}

func expose(dir string, files []string, g graph.Graph, hotspots []metrics.Hotspot) Exposure {
	var e Exposure
	var src risk.Source
	if r, err := covreport.Load(dir); err == nil && r.Path != "" {
		if in, _ := r.Join(dir, files); len(in) > 0 {
			src.Ran, e.From = in, r.Path
		}
	}
	if src.Ran == nil {
		untested, _ := coverage.Split(dir, g, nil)
		src.Untested = map[string]bool{}
		for _, f := range untested {
			src.Untested[f] = true
		}
	}
	e.Hot = risk.HotUncovered(top(hotspots, topHotspots), src)
	wide := risk.WideUncovered(dir, g, src)
	e.Wide = wide[:min(topWide, len(wide))]
	return e
}

func (e Exposure) kind(list string) string {
	if e.From == "" {
		return list + "-untested"
	}
	return list + "-uncovered"
}

func (e Exposure) ran(x risk.Exposed) string {
	if e.From == "" {
		return "no test imports it"
	}
	return fmt.Sprintf("%s of %d lines ran, never ran: %s",
		covreport.Share(x.Counts.LinesHit, x.Counts.Lines), x.Counts.Lines, strings.Join(covreport.Ranges(x.Uncovered), ", "))
}

func (r Report) writeExposure(b *strings.Builder) {
	e := r.Exposure
	b.WriteString("### hotspots with lines no test ran\n\n")
	if e.From != "" {
		fmt.Fprintf(b, "Of the top %d hotspots with churn in the window, the files with lines the suite never ran, read from %s; hottest first. Each row gives the hotspot rank and score beside the share of its lines that ran, not combined.\n\n", topHotspots, e.From)
	} else {
		fmt.Fprintf(b, "Of the top %d hotspots with churn in the window, the files no test imports; hottest first. Structural: no coverage report was read, so an import edge from a test stands in for a line that ran.\n\n", topHotspots)
	}
	if len(e.Hot) == 0 {
		b.WriteString("- none\n")
	}
	for _, h := range e.Hot {
		file := relPath(r.Dir, h.File)
		fmt.Fprintf(b, "- `%s` `%s` - hotspot #%d (score %.3f, churn %d) - %s\n", findingID(e.kind("hot"), []string{file}), file, h.Rank, h.Score, h.Churn, e.ran(h.Exposed))
	}
	b.WriteString("\n")

	b.WriteString("### wide-reach files with lines no test ran\n\n")
	if e.From != "" {
		fmt.Fprintf(b, "The files shipped files depend on, directly or through others, with lines the suite never ran, read from %s; the most shipped dependents first, up to %d. Each row gives the dependent count beside the share of its lines that ran, not combined.\n\n", e.From, topWide)
	} else {
		fmt.Fprintf(b, "The files shipped files depend on, directly or through others, that no test imports; the most shipped dependents first, up to %d. Structural: no coverage report was read, so an import edge from a test stands in for a line that ran.\n\n", topWide)
	}
	if len(e.Wide) == 0 {
		b.WriteString("- none\n")
	}
	for _, w := range e.Wide {
		file := relPath(r.Dir, w.File)
		depend := fmt.Sprintf("%d shipped files depend on it", w.Shipped)
		if w.Shipped == 1 {
			depend = "1 shipped file depends on it"
		}
		fmt.Fprintf(b, "- `%s` `%s` - %s - %s\n", findingID(e.kind("wide"), []string{file}), file, depend, e.ran(w.Exposed))
	}
	b.WriteString("\n")
}

type lineHits struct {
	Hit   int `json:"hit"`
	Found int `json:"found"`
}

type exposedHot struct {
	ID        string    `json:"id"`
	File      string    `json:"file"`
	Hotspot   int       `json:"hotspot"`
	Score     float64   `json:"score"`
	Churn     int       `json:"churn"`
	Lines     *lineHits `json:"lines,omitempty"`
	Uncovered []string  `json:"uncovered,omitempty"`
}

type exposedWide struct {
	ID        string    `json:"id"`
	File      string    `json:"file"`
	Shipped   int       `json:"shipped"`
	Lines     *lineHits `json:"lines,omitempty"`
	Uncovered []string  `json:"uncovered,omitempty"`
}

type exposure struct {
	TestedBy string        `json:"tested_by"`
	Hot      []exposedHot  `json:"hot"`
	Wide     []exposedWide `json:"wide"`
}

func (r Report) exposureJSON() exposure {
	e := r.Exposure
	out := exposure{TestedBy: "imports", Hot: []exposedHot{}, Wide: []exposedWide{}}
	if e.From != "" {
		out.TestedBy = e.From
	}
	lines := func(x risk.Exposed) (*lineHits, []string) {
		if e.From == "" {
			return nil, nil
		}
		return &lineHits{x.Counts.LinesHit, x.Counts.Lines}, covreport.Ranges(x.Uncovered)
	}
	for _, h := range e.Hot {
		file := relPath(r.Dir, h.File)
		l, u := lines(h.Exposed)
		out.Hot = append(out.Hot, exposedHot{findingID(e.kind("hot"), []string{file}), file, h.Rank, h.Score, h.Churn, l, u})
	}
	for _, w := range e.Wide {
		file := relPath(r.Dir, w.File)
		l, u := lines(w.Exposed)
		out.Wide = append(out.Wide, exposedWide{findingID(e.kind("wide"), []string{file}), file, w.Shipped, l, u})
	}
	return out
}
