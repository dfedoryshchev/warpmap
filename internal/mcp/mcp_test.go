package mcp

import (
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "commit.gpgsign=false",
		"-c", "user.name=Ada", "-c", "user.email=a@example.com"}, args...)
	if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func commit(t *testing.T, repo, file, body string) {
	t.Helper()
	p := filepath.Join(repo, filepath.FromSlash(file))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "--", file)
	gitIn(t, repo, "commit", "-m", "edit "+file)
}

func tsFiles(dir string) []string {
	var out []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() && filepath.Ext(p) == ".ts" {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// chain writes src/a.ts -> src/b.ts -> src/c.ts, so both of the others depend on c.
func chain(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range map[string]string{
		"src/a.ts": "import { b } from \"./b\";\nexport const a = b + 1;\n",
		"src/b.ts": "import { c } from \"./c\";\nexport const b = c + 1;\n",
		"src/c.ts": "export const c = 1;\n",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestToolsListOffersRiskAndTestgap(t *testing.T) {
	var names []string
	var riskSchema map[string]any
	for _, spec := range toolSpecs() {
		name := spec["name"].(string)
		names = append(names, name)
		if name == "risk" {
			riskSchema = spec["inputSchema"].(map[string]any)
		}
	}
	if got, want := strings.Join(names, ","), "hotspots,trace,risk,testgap,tests"; got != want {
		t.Fatalf("tools/list offers %s, want %s", got, want)
	}
	files, _ := riskSchema["properties"].(map[string]any)["files"].(map[string]any)
	if files["type"] != "array" {
		t.Fatalf("risk takes files as %v, want an array", files["type"])
	}
	if got := strings.Join(riskSchema["required"].([]string), ","); got != "dir,files" {
		t.Fatalf("risk requires %s, want dir,files", got)
	}
}

func TestTraceToolListsTheDependents(t *testing.T) {
	dir := chain(t)
	spec := "import { a } from \"./a\";\ntest(\"a\", () => a);\n"
	if err := os.WriteFile(filepath.Join(dir, "src", "a.test.ts"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	want := "3 files depend on src/c.ts (2 shipped, 1 test)\nsrc/a.ts\nsrc/b.ts\ntests:\nsrc/a.test.ts\n"
	if got := callText(t, "trace", map[string]any{"dir": dir, "file": "src/c.ts"}); got != want {
		t.Errorf("absolute: trace text = %q, want %q", got, want)
	}
	t.Chdir(dir)
	if got := callText(t, "trace", map[string]any{"dir": ".", "file": "src/c.ts"}); got != want {
		t.Errorf("dot: trace text = %q, want %q", got, want)
	}
}

func TestTestgapToolRanksUntestedFilesByBlastRadius(t *testing.T) {
	dir := chain(t)
	if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	setup := "import { a } from \"../src/a\";\nexport const s = a;\n"
	if err := os.WriteFile(filepath.Join(dir, "tests", "setup.ts"), []byte(setup), 0o644); err != nil {
		t.Fatal(err)
	}
	want := "src/c.ts  3\nsrc/b.ts  2\n"
	if got := callText(t, "testgap", map[string]any{"dir": dir}); got != want {
		t.Errorf("testgap text = %q, want %q", got, want)
	}
}

// the tools read the coverage report the way the command line does, so the two
// cannot disagree about what is tested.
func TestTestgapAndRiskToolsReadTheCoverageReport(t *testing.T) {
	dir := chain(t)
	if err := os.MkdirAll(filepath.Join(dir, "coverage"), 0o755); err != nil {
		t.Fatal(err)
	}
	lcov := "SF:src/a.ts\nDA:1,1\nend_of_record\nSF:src/b.ts\nDA:1,1\nend_of_record\nSF:src/c.ts\nDA:1,0\nend_of_record\n"
	if err := os.WriteFile(filepath.Join(dir, "coverage", "lcov.info"), []byte(lcov), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, want := callText(t, "testgap", map[string]any{"dir": dir}), "src/c.ts  2\n"; got != want {
		t.Errorf("testgap text = %q, want %q", got, want)
	}
	want := "  src/b.ts: blast=1, shipped=1, tested\n"
	if got := callText(t, "risk", map[string]any{"dir": dir, "files": []string{"src/b.ts"}}); !strings.HasPrefix(got, want) {
		t.Errorf("risk text = %q, want it to start with %q", got, want)
	}
}

func TestRiskToolGivesTheVerdictUnderTheProjectThreshold(t *testing.T) {
	dir := chain(t)
	if err := os.WriteFile(filepath.Join(dir, "warpmap.json"), []byte(`{"thresholds":{"blast":1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	risky := callText(t, "risk", map[string]any{"dir": dir, "files": []string{"src/c.ts"}})
	want := "  src/c.ts: blast=2, shipped=2, UNTESTED\ncombined blast radius: 2 files, 2 shipped\n" +
		"verdict: 1 changed file(s) are high-blast AND untested - add tests before changing\n"
	if risky != want {
		t.Errorf("risk on c text = %q, want %q", risky, want)
	}
	calm := callText(t, "risk", map[string]any{"dir": dir, "files": []string{"src/a.ts", "src/b.ts"}})
	want = "  src/a.ts: blast=0, shipped=0, UNTESTED\n  src/b.ts: blast=1, shipped=1, UNTESTED\n" +
		"combined blast radius: 1 files, 1 shipped\nverdict: manageable\n"
	if calm != want {
		t.Errorf("risk on a, b text = %q, want %q", calm, want)
	}
}

func TestTraceAndRiskToolsAnswerAnErrorForAFileThatIsNotInTheGraph(t *testing.T) {
	dir := chain(t)
	for tool, args := range map[string]map[string]any{
		"trace": {"dir": dir, "file": "src/missing.ts"},
		"risk":  {"dir": dir, "files": []string{"src/c.ts", "src/missing.ts"}},
	} {
		text, isError := callResult(t, tool, args)
		if !isError {
			t.Errorf("%s on a missing file was not an error: %q", tool, text)
		}
		if want := "src/missing.ts is not in the graph"; !strings.Contains(text, want) {
			t.Errorf("%s text = %q, want it to name %q", tool, text, want)
		}
	}
}

// selectionProject: src/leaf.ts reaches its test only through the barrel src/index.ts,
// src/other.ts has a test of its own.
func selectionProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range map[string]string{
		"package.json":        `{"name": "p"}`,
		"src/leaf.ts":         "export const leaf = 1;\n",
		"src/index.ts":        "export * from './leaf';\n",
		"src/other.ts":        "export const other = 2;\n",
		"tests/leaf.test.ts":  "import { leaf } from '../src';\ntest('l', () => leaf);\n",
		"tests/other.test.ts": "import { other } from '../src/other';\ntest('o', () => other);\n",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

type testsAnswer struct {
	Tests     []string            `json:"tests"`
	Via       map[string][]string `json:"via"`
	Total     int                 `json:"total"`
	FullSuite bool                `json:"fullSuite"`
	Reason    string              `json:"reason"`
	Forced    []struct {
		File string `json:"file"`
		Why  string `json:"why"`
	} `json:"forced"`
}

func callTests(t *testing.T, args map[string]any) (testsAnswer, string, bool) {
	t.Helper()
	raw := callRaw(t, "tests", args)
	var resp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			Structured *testsAnswer `json:"structuredContent"`
			IsError    bool         `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || len(resp.Result.Content) != 1 {
		t.Fatalf("reply %q: %v", raw, err)
	}
	var ans testsAnswer
	if resp.Result.Structured != nil {
		ans = *resp.Result.Structured
	} else if !resp.Result.IsError {
		t.Fatalf("a successful tests call carries no structuredContent: %s", raw)
	}
	return ans, resp.Result.Content[0].Text, resp.Result.IsError
}

func TestTestsToolReturnsTheSelectionTheCommandPrints(t *testing.T) {
	dir := selectionProject(t)
	ans, text, isError := callTests(t, map[string]any{"dir": dir, "files": []string{"src/leaf.ts", "src/leaf.ts"}})
	if isError || ans.FullSuite {
		t.Fatalf("error %v, full suite %v: %s", isError, ans.FullSuite, text)
	}
	if got := strings.Join(ans.Tests, ","); got != "tests/leaf.test.ts" {
		t.Errorf("tests = %q, want only tests/leaf.test.ts", got)
	}
	if ans.Total != 2 {
		t.Errorf("total = %d, want 2", ans.Total)
	}
	if got := strings.Join(ans.Via["tests/leaf.test.ts"], ","); got != "src/leaf.ts" {
		t.Errorf("via = %q, want src/leaf.ts", got)
	}
	if text != "tests/leaf.test.ts\n" {
		t.Errorf("text = %q, want the paths one per line", text)
	}
	ans, _, _ = callTests(t, map[string]any{"dir": dir, "files": []string{"src/other.ts", "tests/leaf.test.ts"}})
	if got := strings.Join(ans.Tests, ","); got != "tests/leaf.test.ts,tests/other.test.ts" {
		t.Errorf("tests = %q, want both in path order", got)
	}
	ans, _, _ = callTests(t, map[string]any{"dir": dir, "files": []string{"src/leaf.ts", "package.json"}, "ignore": []string{"package.json"}})
	if got := strings.Join(ans.Tests, ","); ans.FullSuite || got != "tests/leaf.test.ts" {
		t.Errorf("ignored package.json: tests = %q, full suite %v", got, ans.FullSuite)
	}
}

func TestTestsToolSaysRunTheFullSuiteForAManifest(t *testing.T) {
	ans, text, isError := callTests(t, map[string]any{"dir": selectionProject(t), "files": []string{"src/leaf.ts", "package.json"}})
	if isError {
		t.Fatalf("run the full suite is an answer, not an error: %s", text)
	}
	if !ans.FullSuite || len(ans.Tests) != 0 {
		t.Errorf("full suite %v, tests %v", ans.FullSuite, ans.Tests)
	}
	if !strings.HasPrefix(ans.Reason, "package.json ") || !strings.Contains(text, "run the full suite: package.json") {
		t.Errorf("reason %q, text %q should name package.json", ans.Reason, text)
	}
	if len(ans.Forced) != 1 || ans.Forced[0].File != "package.json" {
		t.Errorf("forced = %v", ans.Forced)
	}
}

func TestTestsToolReadsABaseRefAndAnswersABadOneAsAToolError(t *testing.T) {
	dir := selectionProject(t)
	gitIn(t, dir, "init")
	gitIn(t, dir, "add", "--", ".")
	gitIn(t, dir, "commit", "-m", "base")
	gitIn(t, dir, "tag", "start")
	commit(t, dir, "src/leaf.ts", "export const leaf = 3;\n")
	ans, text, isError := callTests(t, map[string]any{"dir": dir, "base": "start"})
	if isError || strings.Join(ans.Tests, ",") != "tests/leaf.test.ts" {
		t.Errorf("base start: error %v, tests %v, text %q", isError, ans.Tests, text)
	}
	for label, args := range map[string]map[string]any{
		"unknown ref":   {"dir": dir, "base": "no-such-ref"},
		"option as ref": {"dir": dir, "base": "--output=x"},
		"nothing named": {"dir": dir},
		"both":          {"dir": dir, "base": "start", "files": []string{"src/leaf.ts"}},
	} {
		if _, text, isError := callTests(t, args); !isError || text == "" {
			t.Errorf("%s: error %v, text %q, want a tool error", label, isError, text)
		}
	}
	if ans, _, isError := callTests(t, map[string]any{"dir": dir, "files": []string{"src/other.ts"}}); isError || len(ans.Tests) != 1 {
		t.Errorf("the server answers after a failed call: error %v, tests %v", isError, ans.Tests)
	}
}

func callText(t *testing.T, tool string, args map[string]any) string {
	t.Helper()
	text, _ := callResult(t, tool, args)
	return text
}

func callRaw(t *testing.T, tool string, args map[string]any) []byte {
	t.Helper()
	params, _ := json.Marshal(map[string]any{"name": tool, "arguments": args})
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	handleCall(request{ID: json.RawMessage("1"), Method: "tools/call", Params: params}, tsFiles)
	os.Stdout = stdout
	w.Close()
	raw, _ := io.ReadAll(r)
	return raw
}

func callResult(t *testing.T, tool string, args map[string]any) (string, bool) {
	t.Helper()
	raw := callRaw(t, tool, args)
	var resp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || len(resp.Result.Content) != 1 {
		t.Fatalf("reply %q: %v", raw, err)
	}
	return resp.Result.Content[0].Text, resp.Result.IsError
}

func TestHotspotsToolPrintsPathThenScore(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "proj")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "init")
	// git writes its objects read-only, which the temp-dir cleanup cannot remove on windows.
	t.Cleanup(func() {
		filepath.WalkDir(filepath.Join(repo, ".git"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				os.Chmod(p, 0o666)
			}
			return nil
		})
	})
	branchy := "export function a(x) {\n  if (x) { return 1; }\n  if (!x) { return 2; }\n  return 3;\n}\n"
	commit(t, repo, "src/a.ts", branchy)
	commit(t, repo, "src/a.ts", branchy+"// 2\n")
	commit(t, repo, "src/a.ts", branchy+"// 3\n")
	commit(t, repo, "src/util/b.ts", "export const b = 1;\n")

	want := "src/a.ts  1.000\nsrc/util/b.ts  0.030\n"
	check := func(label, dir string) {
		t.Helper()
		got := callText(t, "hotspots", map[string]any{"dir": dir})
		if got != want {
			t.Errorf("%s: hotspots text = %q, want %q", label, got, want)
		}
		for _, line := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				t.Errorf("%s: line %q has fewer than two fields", label, line)
				continue
			}
			if _, err := strconv.ParseFloat(fields[len(fields)-1], 64); err != nil {
				t.Errorf("%s: line %q does not end in a score", label, line)
			}
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(fields[0]))); err != nil {
				t.Errorf("%s: line %q does not start with a path relative to the project", label, line)
			}
		}
	}

	check("absolute", repo)
	t.Chdir(root)
	check("relative", "proj")
	t.Chdir(repo)
	check("dot", ".")
}
