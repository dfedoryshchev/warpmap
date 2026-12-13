package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func agentsBoth(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	stderr = captureStderr(t, func() int {
		stdout, code = captureStdout(t, func() int { return agentsCmd(args) })
		return code
	})
	return stdout, stderr, code
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAgentsPrintsTheRiskMapFromTheFixtureGraph(t *testing.T) {
	dir := hazardRepo(t, "grow busy")
	out, _, code := agentsBoth(t, dir)
	if code != 0 {
		t.Fatalf("exit %d, output\n%s", code, out)
	}
	for _, want := range []string{
		"<!-- warpmap:begin -->", "<!-- warpmap:end -->",
		"`src/busy.ts`: 2 changes in the window, 1 shipped dependent, no test runs it",
		"run the tests, keep the change local",
		"Where no test runs a file, add one before you change it.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if !strings.Contains(out, "`src/use.ts`: 1 change in the window, 0 shipped dependents") {
		t.Errorf("counts are not pluralised:\n%s", out)
	}
	top1, _, _ := agentsBoth(t, "-n", "1", dir)
	if strings.Contains(top1, "src/use.ts") {
		t.Errorf("-n 1 lists more than one file:\n%s", top1)
	}
}

func TestAgentsOutputWritesOnlyTheMarkedBlock(t *testing.T) {
	dir := hazardRepo(t, "grow busy")
	target := filepath.Join(t.TempDir(), "AGENTS.md")
	above, below := "# House rules\n\nuse tabs\n\n", "\n## Another tool\n\n<!-- other:begin -->\nx\n<!-- other:end -->\n"
	if err := os.WriteFile(target, []byte(above+"<!-- warpmap:begin -->\nstale\n<!-- warpmap:end -->\n"+below), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, code := agentsBoth(t, "-o", target, dir); code != 0 {
		t.Fatalf("exit %d", code)
	}
	first := readFile(t, target)
	if !strings.HasPrefix(first, above) || !strings.HasSuffix(first, below) {
		t.Fatalf("text outside the markers changed:\n%s", first)
	}
	if strings.Count(first, "warpmap:begin") != 1 || strings.Contains(first, "stale") || !strings.Contains(first, "src/busy.ts") {
		t.Fatalf("want exactly one fresh block:\n%s", first)
	}
	if _, _, code := agentsBoth(t, "-o", target, dir); code != 0 {
		t.Fatalf("second run exit %d", code)
	}
	if second := readFile(t, target); second != first {
		t.Errorf("a second run changed the file:\n%s", second)
	}
}

func TestAgentsOutputAppendsToAFileWithNoBlock(t *testing.T) {
	dir := hazardRepo(t, "grow busy")
	target := filepath.Join(t.TempDir(), "AGENTS.md")
	existing := "# rules\nno trailing newline"
	if err := os.WriteFile(target, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, code := agentsBoth(t, "-o", target, dir); code != 0 {
		t.Fatalf("exit %d", code)
	}
	got := readFile(t, target)
	if !strings.HasPrefix(got, existing+"\n\n<!-- warpmap:begin -->") {
		t.Errorf("existing text not kept ahead of the block:\n%s", got)
	}
}

func TestAgentsOutputRefusesAHalfMarkedFile(t *testing.T) {
	dir := hazardRepo(t, "grow busy")
	target := filepath.Join(t.TempDir(), "AGENTS.md")
	body := "# rules\n<!-- warpmap:begin -->\nno end\n"
	if err := os.WriteFile(target, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, code := agentsBoth(t, "-o", target, dir)
	if code == 0 {
		t.Fatalf("a half-marked file was rewritten:\n%s", readFile(t, target))
	}
	if readFile(t, target) != body {
		t.Errorf("the refused file changed")
	}
}

func TestAgentsHintFiresOnlyWhenAClaudeMDLacksTheImport(t *testing.T) {
	dir := hazardRepo(t, "grow busy")
	out := t.TempDir()
	target := filepath.Join(out, "AGENTS.md")

	_, stderr, _ := agentsBoth(t, "-o", target, dir)
	if strings.Contains(stderr, "@AGENTS.md") {
		t.Errorf("hint with no CLAUDE.md present:\n%s", stderr)
	}

	if err := os.WriteFile(filepath.Join(out, "CLAUDE.md"), []byte("# mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, stderr, _ = agentsBoth(t, "-o", target, dir)
	if !strings.Contains(stderr, "Claude Code will not see the block by default") || !strings.Contains(stderr, "@AGENTS.md") {
		t.Errorf("no hint with a CLAUDE.md that lacks the import:\n%s", stderr)
	}
	if got := readFile(t, filepath.Join(out, "CLAUDE.md")); got != "# mine\n" {
		t.Errorf("CLAUDE.md was edited: %q", got)
	}

	if err := os.WriteFile(filepath.Join(out, "CLAUDE.md"), []byte("# mine\n@AGENTS.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, stderr, _ = agentsBoth(t, "-o", target, dir)
	if strings.Contains(stderr, "@AGENTS.md") {
		t.Errorf("hint with the import in place:\n%s", stderr)
	}
}

func TestAgentsUsageErrorExitsTwo(t *testing.T) {
	if _, _, code := agentsBoth(t); code != 2 {
		t.Errorf("want exit 2, got %d", code)
	}
}
