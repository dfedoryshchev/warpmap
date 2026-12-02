package graph

import "testing"

func TestToDotDrawsFilesThatHaveNoEdges(t *testing.T) {
	g := Graph{
		Files: []string{"c.ts", "a.ts", "d.ts", "b.ts"},
		Edges: []Edge{{From: "a.ts", To: "b.ts"}},
	}
	want := "digraph deps {\n  rankdir=LR;\n" +
		"  \"a.ts\";\n" +
		"  \"b.ts\";\n" +
		"  \"c.ts\";\n" +
		"  \"d.ts\";\n" +
		"  \"a.ts\" -> \"b.ts\";\n" +
		"}\n"
	if got := ToDot(g); got != want {
		t.Fatalf("ToDot printed\n%swant\n%s", got, want)
	}
}
