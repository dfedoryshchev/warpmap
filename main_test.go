package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/dfedoryshchev/warpmap/internal/baseline"
	"github.com/dfedoryshchev/warpmap/internal/config"
	"github.com/dfedoryshchev/warpmap/internal/graph"
	"github.com/dfedoryshchev/warpmap/internal/report"
)

// every command prints the same file the same way. half of them used to print
// the path the walk produced, which on windows is backslashed and carries
// whatever prefix the caller typed.
func TestRelIsSlashedAndRelative(t *testing.T) {
	dir := filepath.Join("..", "proj")
	got := rel(dir, filepath.Join("..", "proj", "src", "a.ts"))
	if got != "src/a.ts" {
		t.Fatalf("rel = %q, want %q", got, "src/a.ts")
	}
}

// the caller can name the project any way it likes; what comes out is the same
// path either way. this is the shape that bites - a plain relative directory is
// the one case where relativising a second time succeeds and silently prepends
// `..`, so only the walk's own path may be handed in.
func TestRelFromAPlainRelativeDir(t *testing.T) {
	got := rel("proj", filepath.Join("proj", "src", "a.ts"))
	if got != "src/a.ts" {
		t.Fatalf("rel = %q, want %q", got, "src/a.ts")
	}
}

// some pairs have no relative form at all: filepath.Rel refuses to walk out of
// a base that starts with "..". the file is still printed, slashed, rather than
// coming out as the empty string.
func TestRelFallsBackToSlashedInput(t *testing.T) {
	dir := filepath.Join("..", "proj")
	if _, err := filepath.Rel(dir, filepath.Join("src", "a.ts")); err == nil {
		t.Fatalf("no fallback to exercise: filepath.Rel accepted the pair")
	}
	got := rel(dir, filepath.Join("src", "a.ts"))
	if got != "src/a.ts" {
		t.Fatalf("rel = %q, want %q", got, "src/a.ts")
	}
}

// the walk has to honour the project's own ignore list, not just the built-in
// one. this is the wiring test: config_test proves the matcher, this proves
// sourceFiles actually asks it.
func TestSourceFilesHonoursConfiguredIgnores(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"src", "vendor", "node_modules"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, d, "a.ts"), []byte("export const a=1;\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// with no config the built-ins still apply and nothing else is dropped.
	got := names(dir, sourceFiles(dir))
	if !slices.Contains(got, "vendor/a.ts") {
		t.Fatalf("vendor was dropped without being configured: %v", got)
	}
	if slices.Contains(got, "node_modules/a.ts") {
		t.Fatalf("node_modules survived the default walk: %v", got)
	}

	// naming vendor drops it, and does NOT bring node_modules back.
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(`{"ignore":["vendor"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got = names(dir, sourceFiles(dir))
	if slices.Contains(got, "vendor/a.ts") {
		t.Fatalf("configured ignore had no effect: %v", got)
	}
	if slices.Contains(got, "node_modules/a.ts") {
		t.Fatalf("a project ignore list replaced the built-ins instead of adding to them: %v", got)
	}
	if !slices.Contains(got, "src/a.ts") {
		t.Fatalf("src was swallowed: %v", got)
	}
}

func TestSourceFilesSkipsVirtualEnvironmentsByDefault(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"app/main.py": "import os\n",
		".venv/lib/python3.12/site-packages/x.py": "x = 1\n",
		"venv/lib/python3.12/site-packages/y.py":  "y = 1\n",
		"web/.next/static/chunks/main.js":         "var a=1;\n",
		".turbo/cache/out.js":                     "var b=1;\n",
		"web/src/index.ts":                        "export const c=1;\n",
	}
	for name, src := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := names(dir, sourceFiles(dir))
	slices.Sort(got)
	want := []string{"app/main.py", "web/src/index.ts"}
	if !slices.Equal(got, want) {
		t.Fatalf("walked %v, want only the project's own sources %v", got, want)
	}
}

// the dashboard is the one command whose output is meant to be opened rather
// than read in a terminal, so -o has to produce the same document stdout does,
// and it has to produce one row per source file.
func TestDashboardWritesTheSamePageToAFileAsToStdout(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"src/a.ts": "import { b } from \"./b\";\nexport const a = b + 1;\n",
		"src/b.ts": "export const b = 1;\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	out := filepath.Join(dir, "dashboard.html")
	if code := dashboardCmd([]string{"-o", out, dir}); code != 0 {
		t.Fatalf("dashboard -o exited %d", code)
	}
	page, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("-o wrote nothing: %v", err)
	}

	got := string(page)
	if !strings.HasPrefix(got, "<!doctype html>") || !strings.HasSuffix(got, "</html>\n") {
		t.Fatal("-o did not write a whole document")
	}
	for _, want := range []string{"src/a.ts", "src/b.ts", "2 files, 1 import edges, 2 ranked"} {
		if !strings.Contains(got, want) {
			t.Fatalf("the page is missing %q", want)
		}
	}
	if n := strings.Count(got, "<rect class=\"file\""); n != 2 {
		t.Fatalf("%d boxes on the map, want one per source file (2)", n)
	}
	// the page must not depend on where it was written: a second run into a
	// different file is byte for byte the same document.
	twin := filepath.Join(t.TempDir(), "twin.html")
	if code := dashboardCmd([]string{"-o", twin, dir}); code != 0 {
		t.Fatalf("second dashboard -o exited %d", code)
	}
	again, err := os.ReadFile(twin)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != got {
		t.Fatal("two runs over one project wrote different pages")
	}
}

// analyze is the one command whose output is written for another program to
// read, and it was the one handing out the path the walk produced rather than
// the path every other command prints. named absolutely - which is how a script
// and the ci action both name a project - the graph came back keyed by the
// analysing machine's own absolute, backslashed paths.
func TestAnalyzeDotNamesFilesLikeEveryOtherCommand(t *testing.T) {
	dir := chainProject(t)
	out, code := captureStdout(t, func() int { return analyzeCmd([]string{dir, "--dot"}) })
	if code != 0 {
		t.Fatalf("analyze exited %d", code)
	}
	want := "digraph deps {\n  rankdir=LR;\n" +
		"  \"src/a.ts\";\n" +
		"  \"src/b.ts\";\n" +
		"  \"src/c.ts\";\n" +
		"  \"src/a.ts\" -> \"src/b.ts\";\n" +
		"  \"src/b.ts\" -> \"src/c.ts\";\n" +
		"}\n"
	if out != want {
		t.Fatalf("analyze --dot printed\n%swant\n%s", out, want)
	}
}

func TestAnalyzeJSONNamesFilesLikeEveryOtherCommand(t *testing.T) {
	dir := chainProject(t)
	out, code := captureStdout(t, func() int { return analyzeCmd([]string{dir, "--json"}) })
	if code != 0 {
		t.Fatalf("analyze exited %d", code)
	}
	var g graph.Graph
	if err := json.Unmarshal([]byte(out), &g); err != nil {
		t.Fatalf("analyze --json printed something that is not json: %v\n%s", err, out)
	}
	wantFiles := []string{"src/a.ts", "src/b.ts", "src/c.ts"}
	if !slices.Equal(g.Files, wantFiles) {
		t.Fatalf("files = %v, want %v", g.Files, wantFiles)
	}
	wantEdges := []graph.Edge{{From: "src/a.ts", To: "src/b.ts"}, {From: "src/b.ts", To: "src/c.ts"}}
	if !slices.Equal(g.Edges, wantEdges) {
		t.Fatalf("edges = %v, want %v", g.Edges, wantEdges)
	}
	// the whole point of the spelling: the graph lines up with what the walk -
	// and so every other command - calls the same files.
	walked := names(dir, sourceFiles(dir))
	joined := append([]string(nil), g.Files...)
	sort.Strings(joined)
	if !slices.Equal(joined, walked) {
		t.Fatalf("the graph names files %v, every other command names them %v", joined, walked)
	}
}

// respelling the paths is all it does. a project with no source files still
// encodes the way it always has, so a consumer that already handles the empty
// graph keeps working.
func TestAnalyzeJSONKeepsTheEmptyGraphShape(t *testing.T) {
	out, code := captureStdout(t, func() int { return analyzeCmd([]string{t.TempDir(), "--json"}) })
	if code != 0 {
		t.Fatalf("analyze exited %d", code)
	}
	if want := "{\n  \"Files\": null,\n  \"Edges\": null\n}\n"; out != want {
		t.Fatalf("the empty graph changed shape:\n%swant\n%s", out, want)
	}
}

func TestHotspotsRanksTheCodeNotItsTests(t *testing.T) {
	dir := chainProject(t)
	for name, src := range map[string]string{
		"src/a.test.ts":      "import { a } from \"./a\";\nif (a) { if (a) { if (a) {} } }\n",
		"tests/b.ts":         "import { b } from \"../src/b\";\nif (b) { if (b) { if (b) {} } }\n",
		"src/x/a.spec.tsx":   "import { a } from \"../a\";\nif (a) { if (a) { if (a) {} } }\n",
		"src/__tests__/c.js": "if (1) { if (1) { if (1) {} } }\n",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, code := captureStdout(t, func() int { return hotspotsCmd([]string{dir}) })
	if code != 0 {
		t.Fatalf("hotspots exited %d", code)
	}
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		got = append(got, fields[len(fields)-1])
	}
	sort.Strings(got)
	if want := []string{"src/a.ts", "src/b.ts", "src/c.ts"}; !slices.Equal(got, want) {
		t.Fatalf("hotspots ranked %q, want only the shipped files %q", got, want)
	}
}

// the directory comes first in every example the readme and `warpmap help`
// print, which is the order the flag package cannot read: it stops at the first
// non-flag argument, so everything after the directory was swallowed into
// fset.Args() and the command silently ran with its defaults and exited 0. the
// five tests below are one per flag-taking shape - a count flag, a format flag,
// a value flag on a two-positional command, and the two commands that write a
// file.

func TestHotspotsReadsTheCountFlagAfterTheDirectory(t *testing.T) {
	dir := chainProject(t)
	out, code := captureStdout(t, func() int { return hotspotsCmd([]string{dir, "-n", "1"}) })
	if code != 0 {
		t.Fatalf("hotspots exited %d", code)
	}
	if n := countLines(out); n != 1 {
		t.Fatalf("hotspots <dir> -n 1 printed %d rows, want 1:\n%s", n, out)
	}
}

func TestAnalyzeReadsTheFormatFlagAfterTheDirectory(t *testing.T) {
	dir := chainProject(t)
	out, code := captureStdout(t, func() int { return analyzeCmd([]string{dir, "--json"}) })
	if code != 0 {
		t.Fatalf("analyze exited %d", code)
	}
	if !strings.HasPrefix(out, "{") {
		t.Fatalf("analyze <dir> --json printed the plain summary, not json:\n%s", out)
	}
	dot, code := captureStdout(t, func() int { return analyzeCmd([]string{dir, "--dot"}) })
	if code != 0 {
		t.Fatalf("analyze exited %d", code)
	}
	if !strings.HasPrefix(dot, "digraph") {
		t.Fatalf("analyze <dir> --dot printed the plain summary, not dot:\n%s", dot)
	}
}

func TestTraceReadsTheDepthFlagAfterTheDirectory(t *testing.T) {
	dir := chainProject(t)
	// a.ts -> b.ts -> c.ts, so one hop out of c.ts reaches b.ts and only b.ts.
	out, code := captureStdout(t, func() int {
		return traceCmd([]string{dir, "src/c.ts", "--depth", "1"})
	})
	if code != 0 {
		t.Fatalf("trace exited %d", code)
	}
	if !strings.HasPrefix(out, "1 files depend on") {
		t.Fatalf("trace <dir> <file> --depth 1 did not stop at one hop:\n%s", out)
	}
}

func TestBriefListsDependentsInAStableOrderAndSaysSo(t *testing.T) {
	dir := chainProject(t)
	// a.ts -> b.ts -> c.ts, so both of the others depend on c.ts.
	want := "2 of the 2 dependents, alphabetically:\n  - src/a.ts\n  - src/b.ts\n"
	for i := 0; i < 20; i++ {
		out, code := captureStdout(t, func() int { return briefCmd([]string{dir, "src/c.ts"}) })
		if code != 0 {
			t.Fatalf("brief exited %d", code)
		}
		if !strings.Contains(out, want) {
			t.Fatalf("run %d printed\n%swant it to contain\n%s", i, out, want)
		}
	}
}

func TestReportReadsTheOutputFlagAfterTheDirectory(t *testing.T) {
	dir := chainProject(t)
	dest := filepath.Join(t.TempDir(), "audit.md")
	out, code := captureStdout(t, func() int { return reportCmd([]string{dir, "-o", dest}) })
	if code != 0 {
		t.Fatalf("report exited %d", code)
	}
	if out != "" {
		t.Fatalf("report <dir> -o <file> printed the audit to stdout instead of writing it:\n%s", out)
	}
	md, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("report <dir> -o <file> wrote no file: %v", err)
	}
	if !strings.HasPrefix(string(md), "#") {
		t.Fatalf("the file is not the markdown audit:\n%s", md)
	}
}

func TestDashboardReadsTheOutputFlagAfterTheDirectory(t *testing.T) {
	dir := chainProject(t)
	dest := filepath.Join(t.TempDir(), "dashboard.html")
	out, code := captureStdout(t, func() int { return dashboardCmd([]string{dir, "-o", dest}) })
	if code != 0 {
		t.Fatalf("dashboard exited %d", code)
	}
	if out != "" {
		t.Fatalf("dashboard <dir> -o <file> printed the page to stdout instead of writing it:\n%s", out)
	}
	page, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("dashboard <dir> -o <file> wrote no file: %v", err)
	}
	if !strings.HasPrefix(string(page), "<!doctype html>") {
		t.Fatalf("the file is not the dashboard page:\n%s", page)
	}
}

// the audit's machine-readable half has to reach the same two places its
// markdown does, because the evidence pack is written next to the document it
// backs.
func TestReportWritesTheJSONVariant(t *testing.T) {
	dir := chainProject(t)
	out, code := captureStdout(t, func() int { return reportCmd([]string{dir, "--json"}) })
	if code != 0 {
		t.Fatalf("report --json exited %d", code)
	}
	var pack struct {
		Files    int `json:"files"`
		Edges    int `json:"edges"`
		Hotspots []struct {
			File string `json:"file"`
		} `json:"hotspots"`
	}
	if err := json.Unmarshal([]byte(out), &pack); err != nil {
		t.Fatalf("report --json printed something that is not json: %v\n%s", err, out)
	}
	if pack.Files != 3 || pack.Edges != 2 {
		t.Fatalf("the pack describes a different project: %d files, %d edges", pack.Files, pack.Edges)
	}
	got := make([]string, 0, len(pack.Hotspots))
	for _, h := range pack.Hotspots {
		got = append(got, h.File)
	}
	sort.Strings(got)
	if want := names(dir, sourceFiles(dir)); !slices.Equal(got, want) {
		t.Fatalf("the pack ranks %v, the walk found %v", got, want)
	}

	md, code := captureStdout(t, func() int { return reportCmd([]string{dir}) })
	if code != 0 {
		t.Fatalf("report exited %d", code)
	}
	if !strings.HasPrefix(md, "# warpmap audit") {
		t.Fatalf("the default audit is no longer markdown:\n%s", md)
	}

	dest := filepath.Join(t.TempDir(), "audit.json")
	written, code := captureStdout(t, func() int { return reportCmd([]string{dir, "--json", "-o", dest}) })
	if code != 0 {
		t.Fatalf("report --json -o exited %d", code)
	}
	if written != "" {
		t.Fatalf("report --json -o <file> printed the pack to stdout as well:\n%s", written)
	}
	b, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("report --json -o <file> wrote no file: %v", err)
	}
	if string(b) != out {
		t.Fatalf("-o wrote a different pack than stdout printed:\n%s\n%s", b, out)
	}
}

// the order that already worked has to keep working: accepting flags anywhere is
// only allowed to add spellings, never to move one.
func TestFlagsBeforeTheDirectoryStillWork(t *testing.T) {
	dir := chainProject(t)
	out, code := captureStdout(t, func() int { return hotspotsCmd([]string{"-n", "2", dir}) })
	if code != 0 {
		t.Fatalf("hotspots exited %d", code)
	}
	if n := countLines(out); n != 2 {
		t.Fatalf("hotspots -n 2 <dir> printed %d rows, want 2:\n%s", n, out)
	}
	depth, code := captureStdout(t, func() int {
		return traceCmd([]string{"--depth", "1", dir, "src/c.ts"})
	})
	if code != 0 {
		t.Fatalf("trace exited %d", code)
	}
	if !strings.HasPrefix(depth, "1 files depend on") {
		t.Fatalf("trace --depth 1 <dir> <file> lost its depth limit:\n%s", depth)
	}
}

// pulling positionals out of the middle must not cost the one escape hatch a
// caller has: after an explicit `--` nothing is a flag, however it is spelled.
func TestDoubleDashStillEndsTheFlags(t *testing.T) {
	dir := chainProject(t)
	odd := "src/-n.ts"
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(odd)), []byte("export const n = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := captureStdout(t, func() int { return traceCmd([]string{"--", dir, odd}) })
	if code != 0 {
		t.Fatalf("trace exited %d", code)
	}
	if !strings.HasPrefix(out, "0 files depend on "+odd) {
		t.Fatalf("a file named like a flag was not traced as a file:\n%s", out)
	}
}

// the walk spells a top-level file with no leading separator when the project
// is named `.`, and as `<dir>/...` otherwise, so both spellings have to agree.
func TestTestgapCountsTheSameWhateverTheProjectIsCalled(t *testing.T) {
	dir := chainProject(t)
	if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	setup := "import { a } from \"../src/a\";\nexport const s = a;\n"
	if err := os.WriteFile(filepath.Join(dir, "tests", "setup.ts"), []byte(setup), 0o644); err != nil {
		t.Fatal(err)
	}
	named, code := captureStdout(t, func() int { return testgapCmd([]string{dir}) })
	if code != 0 {
		t.Fatalf("testgap exited %d", code)
	}
	t.Chdir(dir)
	dot, code := captureStdout(t, func() int { return testgapCmd([]string{"."}) })
	if code != 0 {
		t.Fatalf("testgap . exited %d", code)
	}
	want := "2 untested files; the riskiest (highest blast radius) first - test these before you change them:\n" +
		"  blast=3    direct=1   src/c.ts\n  blast=2    direct=1   src/b.ts\n"
	if named != want || dot != want {
		t.Fatalf("testgap <dir> printed\n%stestgap . printed\n%swant\n%s", named, dot, want)
	}
}

func TestRiskFailsOnAnUntestedChangePastTheThreshold(t *testing.T) {
	dir := chainProject(t)
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(`{"thresholds":{"blast":1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := captureStdout(t, func() int { return riskCmd([]string{dir, "src/c.ts"}) })
	want := "  src/c.ts: blast=2, shipped=2, UNTESTED\ncombined blast radius: 2 files, 2 shipped\n" +
		"verdict: 1 changed file(s) are high-blast AND untested - add tests before changing\n"
	if code != 1 || out != want {
		t.Fatalf("risk exited %d and printed\n%swant 1 and\n%s", code, out, want)
	}
	out, code = captureStdout(t, func() int { return riskCmd([]string{dir, "src/a.ts", "src/b.ts"}) })
	want = "  src/a.ts: blast=0, shipped=0, UNTESTED\n  src/b.ts: blast=1, shipped=1, UNTESTED\n" +
		"combined blast radius: 1 files, 1 shipped\nverdict: manageable\n"
	if code != 0 || out != want {
		t.Fatalf("risk exited %d and printed\n%swant 0 and\n%s", code, out, want)
	}
}

func TestTraceAndRiskCountShippedDependentsApartFromTests(t *testing.T) {
	dir := chainProject(t)
	spec := "import { a } from \"./a\";\ntest(\"a\", () => a);\n"
	if err := os.WriteFile(filepath.Join(dir, "src", "a.test.ts"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := captureStdout(t, func() int { return traceCmd([]string{dir, "src/c.ts"}) })
	want := "3 files depend on src/c.ts (2 shipped, 1 test)\n  src/a.ts\n  src/b.ts\n  tests:\n    src/a.test.ts\n"
	if code != 0 || out != want {
		t.Fatalf("trace exited %d and printed\n%swant 0 and\n%s", code, out, want)
	}
	out, code = captureStdout(t, func() int { return riskCmd([]string{dir, "src/c.ts", "src/b.ts"}) })
	want = "  src/c.ts: blast=3, shipped=2, UNTESTED\n  src/b.ts: blast=2, shipped=1, UNTESTED\n" +
		"combined blast radius: 3 files, 2 shipped\nverdict: manageable\n"
	if code != 0 || out != want {
		t.Fatalf("risk exited %d and printed\n%swant 0 and\n%s", code, out, want)
	}
}

func TestTestgapAndRiskTagAFileTestsImportOnlyForTypes(t *testing.T) {
	dir := chainProject(t)
	spec := "import type { c } from \"./c\";\nimport { a } from \"./a\";\ntest(\"a\", () => a);\n"
	if err := os.WriteFile(filepath.Join(dir, "src", "a.test.ts"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := captureStdout(t, func() int { return testgapCmd([]string{dir}) })
	want := "1 untested files and 1 that tests import only for types; the riskiest (highest blast radius) first - test these before you change them:\n" +
		"  blast=3    direct=1   src/c.ts  (types only, checked by the compiler)\n" +
		"  blast=2    direct=1   src/b.ts\n"
	if code != 0 || out != want {
		t.Fatalf("testgap exited %d and printed\n%swant 0 and\n%s", code, out, want)
	}
	out, code = captureStdout(t, func() int { return riskCmd([]string{dir, "src/c.ts"}) })
	want = "  src/c.ts: blast=3, shipped=2, types only, checked by the compiler\n" +
		"combined blast radius: 3 files, 2 shipped\nverdict: manageable\n"
	if code != 0 || out != want {
		t.Fatalf("risk exited %d and printed\n%swant 0 and\n%s", code, out, want)
	}
}

// a.test.ts imports only a.ts, but the suite ran b.ts through it; the report
// says so, and c.ts never ran.
func lcovProject(t *testing.T) string {
	t.Helper()
	dir := chainProject(t)
	spec := "import { a } from \"./a\";\ntest(\"a\", () => a);\n"
	if err := os.WriteFile(filepath.Join(dir, "src", "a.test.ts"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "coverage"), 0o755); err != nil {
		t.Fatal(err)
	}
	lcov := "TN:\nSF:" + filepath.Join(dir, "src", "a.ts") + "\nDA:1,1\nDA:2,1\nLF:2\nLH:2\nend_of_record\n" +
		"TN:\nSF:" + filepath.Join(dir, "src", "b.ts") + "\nDA:1,1\nDA:2,1\nLF:2\nLH:2\nend_of_record\n" +
		"TN:\nSF:" + filepath.Join(dir, "src", "c.ts") + "\nDA:1,0\nLF:1\nLH:0\nend_of_record\n"
	if err := os.WriteFile(filepath.Join(dir, "coverage", "lcov.info"), []byte(lcov), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTestgapAndRiskReadExecutedLinesFromLcov(t *testing.T) {
	dir := lcovProject(t)
	var out string
	var code int
	stderr := captureStderr(t, func() int {
		out, code = captureStdout(t, func() int { return testgapCmd([]string{dir}) })
		return code
	})
	want := "1 untested files; the riskiest (highest blast radius) first - test these before you change them:\n" +
		"  blast=3    direct=1   src/c.ts\n"
	if code != 0 || out != want {
		t.Fatalf("testgap exited %d and printed\n%swant 0 and\n%s", code, out, want)
	}
	if note := "tested: a line ran under the suite, read from coverage/lcov.info\n"; stderr != note {
		t.Fatalf("testgap stderr %q, want %q", stderr, note)
	}
	stderr = captureStderr(t, func() int {
		out, code = captureStdout(t, func() int { return riskCmd([]string{dir, "src/b.ts", "src/c.ts"}) })
		return code
	})
	want = "  src/b.ts: blast=2, shipped=1, tested\n  src/c.ts: blast=3, shipped=2, UNTESTED\n" +
		"combined blast radius: 3 files, 2 shipped\nverdict: manageable\n"
	if code != 0 || out != want {
		t.Fatalf("risk exited %d and printed\n%swant 0 and\n%s", code, out, want)
	}
	if !strings.Contains(stderr, "read from coverage/lcov.info") {
		t.Fatalf("risk stderr %q does not say where tested came from", stderr)
	}
}

func TestTestgapSaysTheImportEdgeIsStructuralWithoutAReport(t *testing.T) {
	dir := chainProject(t)
	stderr := captureStderr(t, func() int {
		_, code := captureStdout(t, func() int { return testgapCmd([]string{dir}) })
		return code
	})
	if want := "tested: a test imports the file (structural; no coverage report at coverage/lcov.info, lcov.info, coverage/coverage-final.json, coverage.xml or cobertura.xml)\n"; stderr != want {
		t.Fatalf("testgap stderr %q, want %q", stderr, want)
	}
}

func TestTestgapJSONNamesWhereTestedCameFrom(t *testing.T) {
	dir := lcovProject(t)
	var out string
	captureStderr(t, func() int {
		var code int
		out, code = captureStdout(t, func() int { return testgapCmd([]string{"--json", dir}) })
		return code
	})
	if !strings.Contains(out, `"tested_by": "coverage/lcov.info"`) || !strings.Contains(out, `"untested": 1`) {
		t.Fatalf("testgap --json printed\n%s", out)
	}
	captureStderr(t, func() int {
		var code int
		out, code = captureStdout(t, func() int { return testgapCmd([]string{"--json", chainProject(t)}) })
		return code
	})
	if !strings.Contains(out, `"tested_by": "imports"`) {
		t.Fatalf("testgap --json without a report printed\n%s", out)
	}
}

func TestReportCarriesTheFilesNoLineOfWhichRan(t *testing.T) {
	dir := lcovProject(t)
	var md string
	captureStderr(t, func() int {
		var code int
		md, code = captureStdout(t, func() int { return reportCmd([]string{dir}) })
		return code
	})
	if want := "- **[low] lcov never-ran** - 1 of the 3 files with lines to run ran none of them under the suite - `src/c.ts`\n"; !strings.Contains(md, want) {
		t.Fatalf("report does not carry the lcov finding %q, it printed\n%s", want, md)
	}
}

func reportBoth(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	stderr = captureStderr(t, func() int {
		stdout, code = captureStdout(t, func() int { return reportCmd(args) })
		return code
	})
	return stdout, stderr, code
}

func TestReportJoinsSarifFindingsWithTheHotspots(t *testing.T) {
	dir := t.TempDir()
	windowProject(t, dir)
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "one")
	scan := filepath.Join(t.TempDir(), "gitleaks.sarif")
	log := `{"version": "2.1.0", "runs": [{"tool": {"driver": {"name": "gitleaks", "version": "8.18.4"}}, "results": [
		{"ruleId": "generic-api-key", "message": {"text": "generic-api-key has detected secret for file src/busy.ts."},
		 "locations": [{"physicalLocation": {"artifactLocation": {"uri": "src/busy.ts"}, "region": {"startLine": 3}}}]}]}]}`
	if err := os.WriteFile(scan, []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}

	md, _, code := reportBoth(t, dir, "--sarif", scan)
	if code != 0 {
		t.Fatalf("report --sarif exited %d", code)
	}
	if want := "- `src/busy.ts:3` - hotspot #1 (score 1.000) - **[medium] gitleaks generic-api-key** - generic-api-key has detected secret for file src/busy.ts.\n"; !strings.Contains(md, want) {
		t.Fatalf("report --sarif does not join the finding to the hotspot, want\n%s\nin\n%s", want, md)
	}
	if want := "- **[medium] gitleaks generic-api-key** - generic-api-key has detected secret for file src/busy.ts. - `src/busy.ts:3`\n"; !strings.Contains(md, want) {
		t.Fatalf("the finding is not in the findings list:\n%s", md)
	}

	plain, _, _ := reportBoth(t, dir)
	if strings.Contains(plain, "scanner findings") || strings.Contains(plain, "gitleaks") {
		t.Fatalf("report without --sarif carries the join:\n%s", plain)
	}
	pack, _, _ := reportBoth(t, dir, "--json")
	if strings.Contains(pack, "findings_in_hotspots") {
		t.Fatalf("report --json without --sarif carries the join key:\n%s", pack)
	}
}

func TestReportNamesASarifFileItCannotRead(t *testing.T) {
	dir := chainProject(t)
	broken := filepath.Join(t.TempDir(), "broken.sarif")
	if err := os.WriteFile(broken, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	md, _, code := reportBoth(t, dir, "--sarif", broken)
	if code != 0 || !strings.Contains(md, "- not read: sarif - "+broken+": ") || !strings.Contains(md, "- coverage: partial\n") {
		t.Fatalf("report exited %d and does not name the unreadable file as a limitation:\n%s", code, md)
	}
	missing := filepath.Join(t.TempDir(), "missing.sarif")
	_, stderr, code := reportBoth(t, dir, "--sarif", missing)
	if code != 2 || !strings.Contains(stderr, missing) {
		t.Fatalf("a --sarif file that is not there: exit %d, stderr %q; want 2 naming it", code, stderr)
	}
}

func TestReportFormatSarifWritesWarpmapsRunAlone(t *testing.T) {
	dir := t.TempDir()
	windowProject(t, dir)
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "one")
	scan := filepath.Join(t.TempDir(), "gitleaks.sarif")
	log := `{"version": "2.1.0", "runs": [{"tool": {"driver": {"name": "gitleaks"}}, "results": [
		{"ruleId": "generic-api-key", "message": {"text": "secret"},
		 "locations": [{"physicalLocation": {"artifactLocation": {"uri": "src/busy.ts"}, "region": {"startLine": 3}}}]}]}]}`
	if err := os.WriteFile(scan, []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}

	out, _, code := reportBoth(t, dir, "--format", "sarif", "--sarif", scan)
	if code != 0 {
		t.Fatalf("report --format sarif exited %d", code)
	}
	var l struct {
		Version string `json:"version"`
		Runs    []struct {
			Tool struct {
				Driver struct {
					Name    string `json:"name"`
					Version string `json:"version"`
				} `json:"driver"`
			} `json:"tool"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		t.Fatalf("report --format sarif is not json: %v\n%s", err, out)
	}
	if l.Version != "2.1.0" || len(l.Runs) != 1 || l.Runs[0].Tool.Driver.Name != "warpmap" || l.Runs[0].Tool.Driver.Version != version {
		t.Fatalf("want one warpmap %s run of SARIF 2.1.0, got %+v", version, l)
	}
	if strings.Contains(out, "generic-api-key") {
		t.Fatalf("the export carries the ingested gitleaks finding:\n%s", out)
	}

	file := filepath.Join(t.TempDir(), "warpmap.sarif")
	if _, _, code := reportBoth(t, dir, "--format", "sarif", "-o", file); code != 0 {
		t.Fatalf("report --format sarif -o exited %d", code)
	}
	if written, err := os.ReadFile(file); err != nil || !strings.Contains(string(written), `"name": "warpmap"`) {
		t.Fatalf("-o did not write the SARIF log: %v\n%s", err, written)
	}

	for _, bad := range [][]string{{"--format", "xml"}, {"--json", "--format", "sarif"}} {
		_, stderr, code := reportBoth(t, append([]string{dir}, bad...)...)
		if code != 2 || stderr == "" {
			t.Fatalf("report %v: exit %d, stderr %q; want a usage error", bad, code, stderr)
		}
	}
	if md, _, code := reportBoth(t, dir, "--format", "markdown"); code != 0 || !strings.HasPrefix(md, "# warpmap audit\n") {
		t.Fatalf("--format markdown is not the markdown audit: exit %d", code)
	}
	if pack, _, code := reportBoth(t, dir, "--json", "--format", "json"); code != 0 || !strings.HasPrefix(pack, "{\n  \"files\"") {
		t.Fatalf("--json with --format json is not the json pack: exit %d", code)
	}
}

func TestReportReadsDependencyFiles(t *testing.T) {
	dir := chainProject(t)
	scan := filepath.Join(t.TempDir(), "grype.json")
	body := `{"descriptor": {"name": "grype", "version": "0.74.0"}, "matches": [{
		"vulnerability": {"id": "GHSA-35jh-r3h4-6jhm", "severity": "High", "description": "Command Injection in lodash", "fix": {"versions": ["4.17.21"], "state": "fixed"}},
		"artifact": {"name": "lodash", "version": "4.17.20", "type": "npm", "purl": "pkg:npm/lodash@4.17.20", "locations": [{"path": "/package-lock.json"}]}}]}`
	if err := os.WriteFile(scan, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	md, _, code := reportBoth(t, dir, "--deps", scan)
	if code != 0 {
		t.Fatalf("report --deps exited %d", code)
	}
	for _, want := range []string{
		"- **[high] grype GHSA-35jh-r3h4-6jhm** - lodash 4.17.20 (npm): Command Injection in lodash - `package-lock.json`\n  - fixed in 4.17.21\n",
		"- `lodash` 4.17.20 (npm) - high 1 - GHSA-35jh-r3h4-6jhm - fixed in 4.17.21 - `package-lock.json`\n",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("report --deps does not carry\n%s\nin\n%s", want, md)
		}
	}
	if plain, _, _ := reportBoth(t, dir); strings.Contains(plain, "## dependencies") {
		t.Fatalf("report without --deps carries the section:\n%s", plain)
	}

	missing := filepath.Join(t.TempDir(), "missing.json")
	_, stderr, code := reportBoth(t, dir, "--deps", missing)
	if code != 2 || !strings.Contains(stderr, missing) {
		t.Fatalf("a --deps file that is not there: exit %d, stderr %q; want 2 naming it", code, stderr)
	}
}

func TestTraceAndRiskRefuseAFileThatIsNotInTheGraph(t *testing.T) {
	dir := chainProject(t)
	run := map[string]func() int{
		"trace": func() int { return traceCmd([]string{dir, "src/missing.ts"}) },
		"risk":  func() int { return riskCmd([]string{dir, "src/c.ts", "src/missing.ts"}) },
	}
	for name, fn := range run {
		var stdout string
		stderr, code := capture(t, &os.Stderr, func() int {
			var c int
			stdout, c = captureStdout(t, fn)
			return c
		})
		if code != 2 {
			t.Errorf("%s on a missing file exited %d, want 2", name, code)
		}
		if stdout != "" {
			t.Errorf("%s on a missing file printed a result:\n%s", name, stdout)
		}
		if want := "src/missing.ts is not in the graph"; !strings.Contains(stderr, want) {
			t.Errorf("%s stderr = %q, want it to name %q", name, stderr, want)
		}
	}
}

func TestRiskSkipMissingAssessesTheRestAndNamesWhatItLeftOut(t *testing.T) {
	dir := chainProject(t)
	var stdout string
	stderr, code := capture(t, &os.Stderr, func() int {
		var c int
		stdout, c = captureStdout(t, func() int {
			return riskCmd([]string{"--skip-missing", dir, "src/c.ts", "src/missing.ts"})
		})
		return c
	})
	want := "  src/c.ts: blast=2, shipped=2, UNTESTED\ncombined blast radius: 2 files, 2 shipped\nverdict: manageable\n"
	if code != 0 || stdout != want {
		t.Fatalf("risk --skip-missing exited %d and printed\n%swant 0 and\n%s", code, stdout, want)
	}
	if !strings.Contains(stderr, "src/missing.ts is not in the graph, not assessed") {
		t.Fatalf("stderr = %q, want it to name the skipped file", stderr)
	}
}

func TestBaselineRefusesToOverwriteAnExistingSnapshotUnlessForced(t *testing.T) {
	dir := chainProject(t)
	snapPath := baseline.Path(dir)

	_, code := captureStdout(t, func() int { return baselineCmd([]string{dir}) })
	if code != 0 {
		t.Fatalf("first baseline exited %d, want 0", code)
	}
	first, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "src", "d.ts"), []byte("import { a } from \"./a\";\nexport const d = a;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout string
	stderr, code := capture(t, &os.Stderr, func() int {
		var c int
		stdout, c = captureStdout(t, func() int { return baselineCmd([]string{dir}) })
		return c
	})
	if code != 2 {
		t.Errorf("second baseline exited %d, want 2", code)
	}
	if stdout != "" {
		t.Errorf("refused baseline printed a result:\n%s", stdout)
	}
	if !strings.Contains(stderr, "baseline already exists") || !strings.Contains(stderr, "--force") {
		t.Errorf("stderr = %q, want it to say a baseline exists and name --force", stderr)
	}
	after, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(first) {
		t.Fatalf("a refused baseline changed the snapshot:\n%s\nwas:\n%s", after, first)
	}

	_, code = captureStdout(t, func() int { return baselineCmd([]string{"--force", dir}) })
	if code != 0 {
		t.Fatalf("baseline --force exited %d, want 0", code)
	}
	forced, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(forced) == string(first) {
		t.Fatal("baseline --force left the old snapshot in place")
	}
}

func TestDiffTellsAMissingBaselineApartFromRiskUp(t *testing.T) {
	dir := chainProject(t)
	diff := func() (stdout, stderr string, code int) {
		t.Helper()
		stderr, code = capture(t, &os.Stderr, func() int {
			var c int
			stdout, c = captureStdout(t, func() int { return diffCmd([]string{dir}) })
			return c
		})
		return stdout, stderr, code
	}

	stdout, stderr, code := diff()
	if code != 2 || stdout != "" || !strings.Contains(stderr, "no baseline") {
		t.Fatalf("diff with no baseline exited %d, stdout %q, stderr %q; want 2, nothing on stdout, and \"no baseline\" on stderr", code, stdout, stderr)
	}

	if err := os.MkdirAll(filepath.Dir(baseline.Path(dir)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(baseline.Path(dir), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code = diff()
	if code != 2 || stdout != "" || !strings.Contains(stderr, "cannot read baseline") || strings.Contains(stderr, "no baseline") {
		t.Fatalf("diff with a malformed baseline exited %d, stdout %q, stderr %q; want 2, nothing on stdout, and \"cannot read baseline\" on stderr", code, stdout, stderr)
	}

	if _, code := captureStdout(t, func() int { return baselineCmd([]string{"--force", dir}) }); code != 0 {
		t.Fatalf("baseline exited %d, want 0", code)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "c.ts"), []byte("import { a } from \"./a\";\nexport const c = a;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, _, code = diff()
	if code != 1 || !strings.Contains(stdout, "verdict: RISK UP") {
		t.Fatalf("diff after adding a cycle exited %d and printed\n%swant 1 and a RISK UP verdict", code, stdout)
	}
}

func TestDiffFailsWhenAFileLosesItsLastImporter(t *testing.T) {
	dir := chainProject(t)
	if _, code := captureStdout(t, func() int { return baselineCmd([]string{"--force", dir}) }); code != 0 {
		t.Fatalf("baseline exited %d, want 0", code)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "b.ts"), []byte("export const b = 2;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, _, code := diffOutput(t, dir)
	if !strings.Contains(stdout, "orphans +1") || code != 1 || !strings.Contains(stdout, "verdict: RISK UP") {
		t.Fatalf("diff after orphaning c.ts exited %d and printed\n%swant orphans +1, a RISK UP verdict and exit 1", code, stdout)
	}
}

func TestDiffPassesWhenOnlyATestFileGrows(t *testing.T) {
	dir := chainProject(t)
	writeFiles(t, dir, map[string]string{
		"src/c.test.ts": "import { c } from \"./c\";\ntest(\"c\", () => expect(c).toBe(1));\n",
	})
	if _, code := captureStdout(t, func() int { return baselineCmd([]string{dir}) }); code != 0 {
		t.Fatalf("baseline exited %d, want 0", code)
	}
	writeFiles(t, dir, map[string]string{
		"src/c.test.ts": "import { c } from \"./c\";\n" +
			"test(\"c\", () => expect(c).toBe(1));\n" +
			"test(\"c is set\", () => { if (c) { expect(c > 0 && c < 2).toBe(true); } });\n" +
			"test(\"c is one\", () => { for (const x of [c]) { if (x !== 1) { throw new Error(\"no\"); } } });\n",
	})
	stdout, _, code := diffOutput(t, dir)
	if code != 0 || !strings.Contains(stdout, "verdict: ok") {
		t.Fatalf("diff after growing only a test exited %d and printed\n%swant 0 and an ok verdict", code, stdout)
	}
	if !strings.Contains(stdout, "1 test file grew") {
		t.Errorf("diff did not say a test file grew:\n%s", stdout)
	}
	if strings.Contains(stdout, "got more complex") {
		t.Errorf("diff listed a test file as more complex:\n%s", stdout)
	}

	writeFiles(t, dir, map[string]string{
		"src/c.ts": "export const c = 1;\nexport function f(x: number) { if (x > 1 && x < 9) { return x; } return 0; }\n",
	})
	stdout, _, code = diffOutput(t, dir)
	if code != 0 || !strings.Contains(stdout, "verdict: WARN") || !strings.Contains(stdout, "src/c.ts") {
		t.Fatalf("diff after growing src/c.ts exited %d and printed\n%swant 0, src/c.ts named and a WARN verdict", code, stdout)
	}
	stdout, _, code = diffOutput(t, dir, "--fail-on", "warn")
	if code != 1 || !strings.Contains(stdout, "verdict: WARN") {
		t.Fatalf("diff --fail-on warn after growing src/c.ts exited %d and printed\n%swant 1 and a WARN verdict", code, stdout)
	}
}

// one file growing by a lot outweighs two files shrinking by a line each: the
// complexity term weighs how far files moved, not how many moved each way.
func TestDiffWeighsComplexityByHowMuchItMoved(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"src/x.ts": "export const x = 1;\n",
		"src/y.ts": "export const y = 1;\nexport const y2 = 2;\n",
		"src/z.ts": "export const z = 1;\nexport const z2 = 2;\n",
	})
	if _, code := captureStdout(t, func() int { return baselineCmd([]string{dir}) }); code != 0 {
		t.Fatalf("baseline exited %d, want 0", code)
	}
	writeFiles(t, dir, map[string]string{
		"src/x.ts": "export const x = 1;\n" + strings.Repeat("export function f(a: number) { if (a > 1 && a < 9) { return a; } return 0; }\n", 20),
		"src/y.ts": "export const y = 1;\n",
		"src/z.ts": "export const z = 1;\n",
	})
	stdout, _, code := diffOutput(t, dir)
	if code != 0 || !strings.Contains(stdout, "verdict: WARN") || !strings.Contains(stdout, "net complexity +138") {
		t.Fatalf("diff exited %d and printed\n%swant 0, net complexity +138 and a WARN verdict", code, stdout)
	}
}

func moduleProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"db/conn.ts":  "export const conn = 1;\n",
		"app/main.ts": "import { conn } from \"../db/conn\";\nimport { f } from \"../ui/form\";\nexport const main = conn + f;\n",
		"ui/form.ts":  "const local = 1;\nexport const f = local;\n",
	})
	return dir
}

func TestDiffNamesANewDependencyBetweenModules(t *testing.T) {
	dir := moduleProject(t)
	if _, code := captureStdout(t, func() int { return baselineCmd([]string{dir}) }); code != 0 {
		t.Fatalf("baseline exited %d, want 0", code)
	}
	// the same line count and no branch, so only the new import can move the verdict
	writeFiles(t, dir, map[string]string{
		"ui/form.ts": "import { conn } from \"../db/conn\";\nexport const f = conn;\n",
	})
	stdout, _, code := diffOutput(t, dir)
	if code != 0 || !strings.Contains(stdout, "ui -> db") || !strings.Contains(stdout, "db has 2 shipped dependents") {
		t.Fatalf("diff exited %d and printed\n%swant 0 and ui -> db named with db's 2 shipped dependents", code, stdout)
	}
	if !strings.Contains(stdout, "verdict: WARN") || !strings.Contains(stdout, "net complexity +0") {
		t.Fatalf("diff printed\n%swant a WARN verdict with no complexity change", stdout)
	}
	if stdout, _, code = diffOutput(t, dir, "--fail-on", "warn"); code != 1 {
		t.Fatalf("diff --fail-on warn exited %d and printed\n%swant 1", code, stdout)
	}
}

func TestDiffSaysAnOldBaselineHasNoImportList(t *testing.T) {
	dir := moduleProject(t)
	if err := os.MkdirAll(filepath.Join(dir, ".warpmap"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := `{"files":3,"edges":2,"cycles":0,"orphans":1,"godModules":0,"complexity":{"db/conn.ts":1,"app/main.ts":3,"ui/form.ts":2},"functions":null}`
	if err := os.WriteFile(filepath.Join(dir, ".warpmap", "baseline.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{
		"ui/form.ts": "import { conn } from \"../db/conn\";\nexport const f = conn;\n",
	})
	stdout, stderr, _ := diffOutput(t, dir)
	if strings.Contains(stdout, "ui -> db") || !strings.Contains(stderr, "new dependencies: unavailable") {
		t.Fatalf("diff against a baseline with no import list printed\n%s\nstderr:\n%swant nothing listed and a note on stderr", stdout, stderr)
	}
}

func diffOutput(t *testing.T, dir string, flags ...string) (stdout, stderr string, code int) {
	t.Helper()
	stderr, code = capture(t, &os.Stderr, func() int {
		var c int
		stdout, c = captureStdout(t, func() int { return diffCmd(append([]string{dir}, flags...)) })
		return c
	})
	return stdout, stderr, code
}

func TestDiffNamesTheFunctionsThatAreNewOrGrew(t *testing.T) {
	dir := chainProject(t)
	installFakeLizard(t, "c.ts=3:1:6;b.ts=5:2:20")
	if _, code := captureStdout(t, func() int { return baselineCmd([]string{dir}) }); code != 0 {
		t.Fatalf("baseline exited %d, want 0", code)
	}

	installFakeLizard(t, "c.ts=22:9:140+2:0:4;b.ts=4:2:18")
	stdout, stderr, code := diffOutput(t, dir)
	if code != 0 {
		t.Fatalf("diff exited %d; per-function changes are printed, they do not move the verdict\n%s%s", code, stdout, stderr)
	}
	for _, want := range []string{
		"2 functions new or grown:\n",
		"  grown  src/c.ts f0 - arguments 1 -> 9, lines 6 -> 140, CCN 3 -> 22\n",
		"  added  src/c.ts f1 - 0 arguments, 4 lines, CCN 2\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("diff did not print %q in\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "src/b.ts") {
		t.Fatalf("a function that shrank was listed:\n%s", stdout)
	}
}

func TestDiffSaysWhenPerFunctionDataIsUnavailable(t *testing.T) {
	dir := chainProject(t)
	if _, code := captureStdout(t, func() int { return baselineCmd([]string{dir}) }); code != 0 {
		t.Fatalf("baseline exited %d, want 0", code)
	}
	installFakeLizard(t, "c.ts=22:9:140")
	stdout, stderr, code := diffOutput(t, dir)
	if code != 0 || strings.Contains(stdout, "new or grown") {
		t.Fatalf("a baseline saved without lizard listed functions as new (exit %d):\n%s", code, stdout)
	}
	if !strings.Contains(stderr, "per-function: unavailable") || !strings.Contains(stderr, "baseline") {
		t.Fatalf("stderr does not say the baseline holds no per-function data:\n%s", stderr)
	}

	t.Setenv("PATH", "")
	if _, code := captureStdout(t, func() int { return baselineCmd([]string{"--force", dir}) }); code != 0 {
		t.Fatalf("baseline --force exited %d, want 0", code)
	}
	stdout, stderr, _ = diffOutput(t, dir)
	if strings.Contains(stdout, "new or grown") || !strings.Contains(stderr, "per-function: unavailable") || !strings.Contains(stderr, "lizard") {
		t.Fatalf("without lizard, diff printed\n%s\nand on stderr\n%s\nwant no function rows and a line naming lizard", stdout, stderr)
	}
}

// git reads the path it is given from inside the project, so a project named
// relative to where the caller stands used to match no history at all and
// every file printed `authors=0`.
func TestOwnershipCountsTheSameWhateverTheProjectIsCalled(t *testing.T) {
	dir := chainProject(t)
	git := func(args ...string) {
		t.Helper()
		full := append([]string{"-C", dir, "-c", "commit.gpgsign=false", "-c", "user.name=Ada", "-c", "user.email=a@example.com"}, args...)
		if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init")
	// git writes its objects read-only, which the temp-dir cleanup cannot remove on windows.
	t.Cleanup(func() {
		filepath.WalkDir(filepath.Join(dir, ".git"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				os.Chmod(p, 0o666)
			}
			return nil
		})
	})
	git("add", "--", "src")
	git("commit", "-m", "add the chain")

	want := map[string]int{"src/a.ts": 1, "src/b.ts": 1, "src/c.ts": 1}
	if got := authorCounts(t, dir); !maps.Equal(got, want) {
		t.Fatalf("ownership <absolute> counted %v, want %v", got, want)
	}
	t.Chdir(filepath.Dir(dir))
	if got := authorCounts(t, filepath.Base(dir)); !maps.Equal(got, want) {
		t.Fatalf("ownership <relative> counted %v, want %v", got, want)
	}
}

func TestGodListsOnlyFilesAtTheThresholdUnlessAskedForAll(t *testing.T) {
	dir := chainProject(t)
	out, code := captureStdout(t, func() int { return godCmd([]string{dir}) })
	if code != 0 {
		t.Fatalf("god exited %d", code)
	}
	if n := godRows(out); n != 0 {
		t.Fatalf("god listed %d files on a project where none reaches %d, output:\n%s", n, graph.GodThreshold, out)
	}
	out, code = captureStdout(t, func() int { return godCmd([]string{dir, "--all"}) })
	if code != 0 {
		t.Fatalf("god --all exited %d", code)
	}
	if n := godRows(out); n != 3 {
		t.Fatalf("god --all listed %d files, want all 3:\n%s", n, out)
	}
}

// god, the report's finding and the baseline's count are three readers of one
// definition; a hub one importer short of the threshold has to be a god module
// to none of them, and one more importer has to make it one to all three.
func TestGodReportAndBaselineAgreeOnWhatAGodModuleIs(t *testing.T) {
	for _, importers := range []int{graph.GodThreshold - 1, graph.GodThreshold} {
		dir := hubProject(t, importers)
		files := sourceFiles(dir)
		want := 0
		if importers >= graph.GodThreshold {
			want = 1
		}

		out, code := captureStdout(t, func() int { return godCmd([]string{dir}) })
		if code != 0 {
			t.Fatalf("god exited %d", code)
		}
		if n := godRows(out); n != want {
			t.Fatalf("%d importers: god listed %d files, want %d, output:\n%s", importers, n, want, out)
		}

		found := 0
		for _, f := range report.Findings(graph.Build(files), dir) {
			if f.RuleID == "god-module" {
				found++
			}
		}
		if found != want {
			t.Fatalf("%d importers: report has %d god-module findings, want %d", importers, found, want)
		}

		if n := baseline.Capture(dir, files).GodModules; n != want {
			t.Fatalf("%d importers: baseline counts %d god modules, want %d", importers, n, want)
		}
	}
}

// hubProject writes hub.ts and n files that each import it, so hub.ts has a
// fan-in of exactly n and every other file a fan-out of 1.
func hubProject(t *testing.T, n int) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hub.ts"), []byte("export const hub = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		src := fmt.Sprintf("import { hub } from \"./hub\";\nexport const u%d = hub;\n", i)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("u%d.ts", i)), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// barrelProject writes index.ts holding nothing but n re-exports, one file per
// export; own, when set, is appended to the index as code of its own.
func barrelProject(t *testing.T, n int, own string) string {
	t.Helper()
	dir := t.TempDir()
	index := "// everything the folder offers\n\n"
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("m%d", i)
		if err := os.WriteFile(filepath.Join(dir, name+".ts"), []byte(fmt.Sprintf("export const %s = %d;\n", name, i)), 0o644); err != nil {
			t.Fatal(err)
		}
		if i%2 == 0 {
			index += fmt.Sprintf("export * from \"./%s\";\n", name)
		} else {
			index += fmt.Sprintf("export { %s } from \"./%s\"; /* named */\n", name, name)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "index.ts"), []byte(index+own), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestAReExportBarrelIsNotAGodModule(t *testing.T) {
	dir := barrelProject(t, 25, "")
	files := sourceFiles(dir)

	out, code := captureStdout(t, func() int { return godCmd([]string{dir}) })
	if code != 0 {
		t.Fatalf("god exited %d", code)
	}
	if n := godRows(out); n != 0 {
		t.Fatalf("god listed %d files for a barrel, output:\n%s", n, out)
	}
	if !strings.Contains(out, "1 re-export barrel left out") {
		t.Fatalf("god does not say how many barrels it left out, output:\n%s", out)
	}
	for _, f := range report.Findings(graph.Build(files), dir) {
		if f.RuleID == "god-module" {
			t.Fatalf("report names a barrel as a god module: %s", f.Message)
		}
	}
	if n := baseline.Capture(dir, files).GodModules; n != 0 {
		t.Fatalf("baseline counts %d god modules for a barrel, want 0", n)
	}
}

func TestAFileWithCodeOfItsOwnIsStillAGodModuleAmongItsReExports(t *testing.T) {
	dir := barrelProject(t, 25, "export const registry = new Map();\n")
	files := sourceFiles(dir)

	out, _ := captureStdout(t, func() int { return godCmd([]string{dir}) })
	if n := godRows(out); n != 1 || strings.Contains(out, "barrel") {
		t.Fatalf("god want 1 row and no barrel line, output:\n%s", out)
	}
	if n := baseline.Capture(dir, files).GodModules; n != 1 {
		t.Fatalf("baseline counts %d god modules, want 1", n)
	}
}

func TestGodAllStillRanksTheBarrel(t *testing.T) {
	dir := barrelProject(t, 25, "")
	out, _ := captureStdout(t, func() int { return godCmd([]string{dir, "--all"}) })
	if !strings.Contains(out, "index.ts") {
		t.Fatalf("god --all leaves the barrel out:\n%s", out)
	}
}

func godRows(out string) int {
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "in=") {
			n++
		}
	}
	return n
}

// chainProject writes a three-file import chain: a.ts -> b.ts -> c.ts. it gives
// hotspots more than one row to cap and trace more than one hop to stop at.
func chainProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"src/a.ts": "import { b } from \"./b\";\nexport const a = b + 1;\n",
		"src/b.ts": "import { c } from \"./c\";\nexport const b = c + 1;\n",
		"src/c.ts": "export const c = 1;\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// captureStdout runs fn with os.Stdout pointed at a pipe and returns everything
// it printed. the commands print with fmt.Printf, so reading the descriptor back
// is the only way to assert on what the caller actually sees.
func captureStdout(t *testing.T, fn func() int) (string, int) {
	t.Helper()
	return capture(t, &os.Stdout, fn)
}

func captureStderr(t *testing.T, fn func() int) string {
	t.Helper()
	out, _ := capture(t, &os.Stderr, fn)
	return out
}

func capture(t *testing.T, stream **os.File, fn func() int) (string, int) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := *stream
	*stream = w
	read := make(chan string, 1)
	go func() {
		var b strings.Builder
		io.Copy(&b, r)
		read <- b.String()
	}()
	code := fn()
	*stream = saved
	w.Close()
	out := <-read
	r.Close()
	return out, code
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	return len(strings.Split(strings.TrimSuffix(s, "\n"), "\n"))
}

func names(dir string, files []string) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, rel(dir, f))
	}
	sort.Strings(out)
	return out
}
