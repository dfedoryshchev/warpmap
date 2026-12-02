package graph

import (
	"fmt"
	"sort"
	"strings"
)

// ToDot renders the graph as graphviz dot. pipe through `dot -Tsvg` to render an image.
func ToDot(g Graph) string {
	var b strings.Builder
	b.WriteString("digraph deps {\n  rankdir=LR;\n")
	files := append([]string(nil), g.Files...)
	sort.Strings(files)
	for _, f := range files {
		fmt.Fprintf(&b, "  %q;\n", f)
	}
	for _, e := range g.Edges {
		if e.TypeOnly {
			fmt.Fprintf(&b, "  %q -> %q [style=dashed];\n", e.From, e.To)
			continue
		}
		fmt.Fprintf(&b, "  %q -> %q;\n", e.From, e.To)
	}
	b.WriteString("}\n")
	return b.String()
}
