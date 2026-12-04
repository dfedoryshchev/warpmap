package report

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/dfedoryshchev/warpmap/internal/metrics"
)

// decoded is read back from the encoded pack rather than reusing the renderer's
// own types, so a field renamed on one side fails the test instead of following
// it.
type decoded struct {
	Files    int `json:"files"`
	Edges    int `json:"edges"`
	Findings []struct {
		ID string `json:"id"`
	} `json:"findings"`
	Maturity []struct {
		Kind  string `json:"kind"`
		Count int    `json:"count"`
		Items []struct {
			ID     string   `json:"id"`
			Detail string   `json:"detail"`
			Files  []string `json:"files"`
		} `json:"items"`
	} `json:"maturity"`
	Hotspots []struct {
		File       string  `json:"file"`
		Score      float64 `json:"score"`
		Churn      int     `json:"churn"`
		Complexity int     `json:"complexity"`
	} `json:"hotspots"`
}

// the json variant is a second renderer over one report, so the thing worth
// pinning is not its shape but that it states what the markdown states. two
// renderers that can disagree about the same run is the duplication this tool
// exists to find.
func TestJSONStatesWhatTheMarkdownStates(t *testing.T) {
	dir := auditProject(t)
	r := Build(dir, sources(t, dir), metrics.Churn{"src/hub.ts": 9, "src/p.ts": 4, "src/q.ts": 2}, nil)

	raw, err := r.JSON()
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	var got decoded
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("the evidence pack is not json: %v\n%s", err, raw)
	}
	md := r.Markdown()

	if got.Files != r.Files || got.Edges != r.Edges {
		t.Fatalf("json says %d files / %d edges, the report holds %d / %d", got.Files, got.Edges, r.Files, r.Edges)
	}
	if want := fmt.Sprintf("- files: %d\n- import edges: %d\n- findings: %d\n", got.Files, got.Edges, len(got.Findings)); !strings.Contains(md, want) {
		t.Fatalf("the markdown summary does not match the json one, want\n%s\ngot\n%s", want, md)
	}

	if len(got.Maturity) != len(r.Maturity) {
		t.Fatalf("json carries %d maturity rows, the report holds %d", len(got.Maturity), len(r.Maturity))
	}
	kinds := map[string]bool{}
	for i, m := range got.Maturity {
		if m.Kind != r.Maturity[i].Kind || m.Count != r.Maturity[i].Count {
			t.Fatalf("row %d reordered or recounted: json has %s %d, the report %s %d", i, m.Kind, m.Count, r.Maturity[i].Kind, r.Maturity[i].Count)
		}
		if !strings.Contains(md, "### "+r.Maturity[i].heading()+"\n") {
			t.Fatalf("row %d is not headed in the markdown: %s", i, r.Maturity[i].heading())
		}
		for _, it := range m.Items {
			kinds[m.Kind] = true
			if line := fmt.Sprintf("- `%s` %s\n", it.ID, it.Detail); !strings.Contains(md, line) {
				t.Fatalf("%s item is not in the markdown:\n%s", m.Kind, line)
			}
		}
	}
	for _, k := range []string{"god-module", "cycle", "dead-code"} {
		if !kinds[k] {
			t.Fatalf("the fixture no longer produces a %s item: %+v", k, got.Maturity)
		}
	}

	rows := strings.Count(md, "\n| 0.") + strings.Count(md, "\n| 1.")
	if rows != len(got.Hotspots) {
		t.Fatalf("the markdown table has %d rows, json carries %d hotspots", rows, len(got.Hotspots))
	}
	for i, h := range got.Hotspots {
		row := fmt.Sprintf("| %.3f | %d | %d | %s |\n", h.Score, h.Churn, h.Complexity, h.File)
		if !strings.Contains(md, row) {
			t.Fatalf("hotspot %d is not in the markdown table:\n%s", i, row)
		}
	}
	if got.Hotspots[0].Churn != 9 {
		t.Fatalf("the ranking did not survive the encoding: top row is %+v", got.Hotspots[0])
	}
}

// the pack is handed to whoever bought the audit, so it must name files the way
// the markdown does and not the way the analysing machine's disk does.
func TestJSONNamesFilesRelativeToTheProject(t *testing.T) {
	dir := auditProject(t)
	r := Build(dir, sources(t, dir), metrics.Churn{"src/hub.ts": 1}, nil)

	raw, err := r.JSON()
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if strings.Contains(string(raw), filepath.ToSlash(dir)) {
		t.Fatalf("the pack carries the analysing machine's own path:\n%s", raw)
	}
	var got decoded
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, h := range got.Hotspots {
		if strings.Contains(h.File, "\\") || strings.HasPrefix(h.File, "/") || !strings.HasPrefix(h.File, "src/") {
			t.Fatalf("hotspot file %q is not a slashed project-relative path", h.File)
		}
	}
}

// a measurement a reader cannot act on without re-running another command is a
// bare count: each item has to name the files behind it, in the document and in
// the pack.
func TestEveryMaturityItemNamesItsFiles(t *testing.T) {
	dir := auditProject(t)
	r := Build(dir, sources(t, dir), metrics.Churn{}, nil)
	raw, err := r.JSON()
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	var got decoded
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	md := r.Markdown()

	type item struct {
		Kind, Detail string
		Files        []string
	}
	var items []item
	for _, m := range got.Maturity {
		for _, it := range m.Items {
			items = append(items, item{m.Kind, it.Detail, it.Files})
		}
	}
	byKind := map[string][]string{}
	for _, f := range items {
		if len(f.Files) == 0 {
			t.Fatalf("the %s finding names no files: %+v", f.Kind, f)
		}
		for _, p := range f.Files {
			if strings.Contains(p, "\\") || strings.HasPrefix(p, "/") || !strings.HasPrefix(p, "src/") {
				t.Fatalf("%s names %q, not a slashed project-relative path", f.Kind, p)
			}
		}
		shown := f.Files
		if len(shown) > namedFiles {
			shown = shown[:namedFiles]
			more := fmt.Sprintf("and %d more", len(f.Files)-namedFiles)
			if !strings.HasSuffix(f.Detail, more) {
				t.Fatalf("%s lists %d files and its detail does not end %q: %s", f.Kind, len(f.Files), more, f.Detail)
			}
		}
		for _, p := range shown {
			if !strings.Contains(f.Detail, p) {
				t.Fatalf("the %s detail does not name %s: %s", f.Kind, p, f.Detail)
			}
		}
		if len(f.Files) > namedFiles && strings.Contains(f.Detail, f.Files[namedFiles]) {
			t.Fatalf("the %s detail names more than %d files: %s", f.Kind, namedFiles, f.Detail)
		}
		if !strings.Contains(md, f.Detail) {
			t.Fatalf("the markdown does not carry the %s detail: %s", f.Kind, f.Detail)
		}
		byKind[f.Kind] = f.Files
	}

	if want := []string{"src/hub.ts"}; strings.Join(byKind["god-module"], ",") != strings.Join(want, ",") {
		t.Fatalf("god-module names %v, want %v", byKind["god-module"], want)
	}
	cycle := append([]string{}, byKind["cycle"]...)
	sort.Strings(cycle)
	if strings.Join(cycle, ",") != "src/p.ts,src/q.ts" {
		t.Fatalf("cycle names %v, want src/p.ts and src/q.ts", byKind["cycle"])
	}
	dead := byKind["dead-code"]
	if len(dead) != 20 || dead[0] != "src/leaf00.ts" || dead[19] != "src/leaf19.ts" {
		t.Fatalf("dead-code names %v, want the 20 leaves in order", dead)
	}
}

// a project with nothing to say still answers in the same shape: a consumer
// iterating the pack must not have to special-case null.
func TestJSONKeepsEmptyListsAsLists(t *testing.T) {
	r := Build(t.TempDir(), nil, metrics.Churn{}, nil)
	raw, err := r.JSON()
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	for _, want := range []string{"\"coupling\": []", "\"findings\": []", "\"hotspots\": []"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("want %s in\n%s", want, raw)
		}
	}
	if !strings.HasSuffix(string(raw), "\n") {
		t.Fatalf("the pack does not end in a newline:\n%q", raw)
	}
}

// auditProject writes a project that produces one of every finding: a hub 20
// files import (god-module), a two-file import cycle, and the importers
// themselves, which nothing imports (dead-code).
func auditProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(src, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("hub.ts", "export const hub = 1;\nif (hub) { console.log(hub); }\n")
	for i := 0; i < 20; i++ {
		write(fmt.Sprintf("leaf%02d.ts", i), "import { hub } from \"./hub\";\nexport const leaf = hub;\n")
	}
	write("p.ts", "import { q } from \"./q\";\nexport const p = q;\n")
	write("q.ts", "import { p } from \"./p\";\nexport const q = p;\n")
	return dir
}

func sources(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && filepath.Ext(p) == ".ts" {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
