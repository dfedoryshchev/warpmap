package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/coverage"
	"github.com/dfedoryshchev/warpmap/internal/covreport"
	"github.com/dfedoryshchev/warpmap/internal/graph"
	"github.com/dfedoryshchev/warpmap/internal/signal"
)

// Measure is one row of the maturity section: what a check counted, out of how
// many when Share is set, how it counted, and the files behind it as items that
// carry warpmap's ids. It rates nothing.
type Measure struct {
	Kind     string
	Count    int
	Of       int
	Share    bool
	Measured string
	Items    []Finding
}

// measure renders the maturity rows, in the order the report prints them.
func measure(dir string, files []string, g graph.Graph) []Measure {
	rows := []Measure{
		{Kind: "god-module", Measured: fmt.Sprintf("files whose imports in plus imports out reach %d; a file that only re-exports others is left out", graph.GodThreshold)},
		{Kind: "cycle", Measured: "sets of two or more files that all reach each other through imports, each set counted once; type-only imports are left out"},
		{Kind: "dead-code", Measured: "source files nothing imports, leaving out entry points by name (index, main, app), .d.ts files, tool configs, test files and Python package markers"},
	}
	for i := range rows {
		rows[i].Items = []Finding{}
	}
	for _, f := range Findings(g, dir) {
		for i := range rows {
			if rows[i].Kind == f.RuleID {
				rows[i].Items = append(rows[i].Items, f)
				rows[i].Count++
			}
		}
	}
	if dead := &rows[2]; len(dead.Items) > 0 {
		dead.Count = len(dead.Items[0].Locations)
	}
	return append(rows, untested(dir, files, g), typeOnly(dir, g))
}

func untested(dir string, files []string, g graph.Graph) Measure {
	ran, from, _ := covreport.Tested(dir, files)
	gaps, typesOnly := coverage.Split(dir, g, ran)
	m := Measure{Kind: "untested", Share: true, Count: len(gaps), Items: []Finding{}}
	for _, f := range g.Files {
		if !coverage.IsTest(relPath(dir, f)) {
			m.Of++
		}
	}
	if ran != nil {
		m.Measured = "source files none of whose lines ran under the suite, read from " + from
	} else {
		m.Measured = "source files no test imports (an import edge from a test, not a line that ran)"
	}
	if len(typesOnly) > 0 {
		m.Measured += fmt.Sprintf("; %s that tests import only for their types not counted", countFiles(len(typesOnly)))
	}
	m.Items = item(m.Kind, relPaths(dir, gaps))
	return m
}

func typeOnly(dir string, g graph.Graph) Measure {
	m := Measure{Kind: "type-only-edges", Share: true, Of: len(g.Edges),
		Measured: "TypeScript imports and re-exports that name only types (`import type`, or braces in which every name is marked `type`), which the compiler erases; a Python import is never counted"}
	from := map[string]bool{}
	for _, e := range g.Edges {
		if e.TypeOnly {
			m.Count++
			from[relPath(dir, e.From)] = true
		}
	}
	files := make([]string, 0, len(from))
	for f := range from {
		files = append(files, f)
	}
	m.Items = item(m.Kind, files)
	if len(m.Items) > 0 {
		m.Items[0].Message = "in " + m.Items[0].Message
	}
	return m
}

// item is the one item of a row that is counted once per project, so like the
// dead-code finding its id takes no files and survives them changing.
func item(kind string, files []string) []Finding {
	if len(files) == 0 {
		return []Finding{}
	}
	sort.Strings(files)
	return []Finding{{
		ID:         findingID(kind, nil),
		SourceTool: signal.Warpmap,
		RuleID:     kind,
		Message:    fmt.Sprintf("%s: %s", countFiles(len(files)), name(files, ", ")),
		Locations:  locations(files),
	}}
}

func (m Measure) heading() string {
	share := func(unit string) string {
		s := fmt.Sprintf("%d of %d%s", m.Count, m.Of, unit)
		if m.Of > 0 {
			s += fmt.Sprintf(" (%.0f%%)", 100*float64(m.Count)/float64(m.Of))
		}
		return s
	}
	switch m.Kind {
	case "god-module":
		return fmt.Sprintf("god modules: %d", m.Count)
	case "cycle":
		return fmt.Sprintf("import cycles: %d", m.Count)
	case "dead-code":
		return "dead code: " + countFiles(m.Count)
	case "untested":
		return "untested: " + share(" source files")
	}
	return "type-only edges: " + share("")
}

func (r Report) writeMaturity(b *strings.Builder) {
	b.WriteString("## maturity\n\n")
	b.WriteString("Measurements, not a rating: what each check counted, how it counted, and the files behind it.\n\n")
	for _, m := range r.Maturity {
		fmt.Fprintf(b, "### %s\n\n", m.heading())
		fmt.Fprintf(b, "Measured as %s.\n\n", m.Measured)
		if len(m.Items) == 0 {
			b.WriteString("- none\n")
		}
		for _, it := range m.Items {
			fmt.Fprintf(b, "- `%s` %s\n", it.ID, it.Message)
		}
		b.WriteString("\n")
	}
}

type measured struct {
	Kind     string         `json:"kind"`
	Count    int            `json:"count"`
	Of       *int           `json:"of,omitempty"`
	Measured string         `json:"measured"`
	Items    []measuredItem `json:"items"`
}

type measuredItem struct {
	ID     string   `json:"id"`
	Detail string   `json:"detail"`
	Files  []string `json:"files"`
}

func (r Report) maturityJSON() []measured {
	out := []measured{}
	for _, m := range r.Maturity {
		row := measured{Kind: m.Kind, Count: m.Count, Measured: m.Measured, Items: []measuredItem{}}
		if m.Share {
			of := m.Of
			row.Of = &of
		}
		for _, it := range m.Items {
			row.Items = append(row.Items, measuredItem{ID: it.ID, Detail: it.Message, Files: Files(it)})
		}
		out = append(out, row)
	}
	return out
}
