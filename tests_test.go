package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testsBoth(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	stderr = captureStderr(t, func() int {
		stdout, code = captureStdout(t, func() int { return testsCmd(args) })
		return code
	})
	return stdout, stderr, code
}

// src/leaf.ts reaches its test only through the barrel src/index.ts; src/other.ts
// has a test of its own; src/shape.ts is named by a test for its types alone.
func selectionProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"package.json":          `{"name": "p"}`,
		"README.md":             "# p\n",
		"src/leaf.ts":           "export const leaf = 1;\n",
		"src/index.ts":          "export * from './leaf';\n",
		"src/other.ts":          "export const other = 2;\n",
		"src/shape.ts":          "export interface Shape { n: number }\n",
		"tests/leaf.test.ts":    "import { leaf } from '../src';\ntest('l', () => leaf);\n",
		"tests/other.test.ts":   "import { other } from '../src/other';\ntest('o', () => other);\n",
		"tests/shape.test-d.ts": "import type { Shape } from '../src/shape';\nconst s: Shape = { n: 1 };\n",
	})
	return dir
}

func TestTestsSelectsTheTestBehindABarrelAndNotAnUnrelatedOne(t *testing.T) {
	dir := selectionProject(t)
	out, errOut, code := testsBoth(t, dir, "src/leaf.ts")
	if code != 0 {
		t.Fatalf("exit %d, stderr\n%s", code, errOut)
	}
	if out != "tests/leaf.test.ts\n" {
		t.Errorf("stdout = %q, want only tests/leaf.test.ts", out)
	}
	if !strings.Contains(errOut, "1 of 3 test files selected") {
		t.Errorf("stderr should count the selection against every test file:\n%s", errOut)
	}
}

func TestTestsCountsATypeOnlyImport(t *testing.T) {
	out, _, code := testsBoth(t, selectionProject(t), "src/shape.ts")
	if code != 0 || out != "tests/shape.test-d.ts\n" {
		t.Errorf("exit %d, stdout %q; a type change breaks the type test that names it", code, out)
	}
}

func TestTestsListsAChangedTestAndKeepsAStableOrder(t *testing.T) {
	out, _, code := testsBoth(t, selectionProject(t), "tests/other.test.ts", "src/leaf.ts", "src/other.ts")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if out != "tests/leaf.test.ts\ntests/other.test.ts\n" {
		t.Errorf("stdout = %q, want the two tests once each in path order", out)
	}
}

func TestTestsSaysRunTheFullSuiteForAFileTheGraphCannotPlace(t *testing.T) {
	out, errOut, code := testsBoth(t, selectionProject(t), "src/leaf.ts", "package.json")
	if code != 3 {
		t.Errorf("exit %d, want 3", code)
	}
	if out != "" {
		t.Errorf("stdout = %q, want nothing a runner could read as a partial list", out)
	}
	if !strings.Contains(errOut, "run the full suite") || !strings.Contains(errOut, "package.json") {
		t.Errorf("stderr should say run the full suite and name package.json:\n%s", errOut)
	}
}

func TestTestsSaysRunTheFullSuiteForAToolConfigTheGraphHolds(t *testing.T) {
	dir := selectionProject(t)
	writeFiles(t, dir, map[string]string{"vitest.config.ts": "export default {};\n"})
	out, errOut, code := testsBoth(t, dir, "vitest.config.ts")
	if code != 3 || out != "" || !strings.Contains(errOut, "run the full suite: vitest.config.ts") {
		t.Errorf("exit %d, stdout %q, stderr\n%s", code, out, errOut)
	}
}

func TestTestsIgnoreExcusesAFile(t *testing.T) {
	out, errOut, code := testsBoth(t, selectionProject(t), "--ignore", "package.json", "--ignore", "*.md", "src/leaf.ts", "package.json", "README.md")
	if code != 0 || out != "tests/leaf.test.ts\n" {
		t.Errorf("exit %d, stdout %q, stderr\n%s", code, out, errOut)
	}
}

func TestTestsAChangedConftestSelectsEveryTestUnderItsDirectory(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"pkg/__init__.py":           "",
		"pkg/a.py":                  "A = 1\n",
		"tests/unit/conftest.py":    "import pytest\n",
		"tests/unit/test_a.py":      "def test_a():\n    assert True\n",
		"tests/unit/deep/test_b.py": "def test_b():\n    assert True\n",
		"tests/other/test_c.py":     "def test_c():\n    assert True\n",
	})
	out, errOut, code := testsBoth(t, dir, "tests/unit/conftest.py")
	if code != 0 {
		t.Fatalf("exit %d, stderr\n%s", code, errOut)
	}
	if out != "tests/unit/deep/test_b.py\ntests/unit/test_a.py\n" {
		t.Errorf("stdout = %q, want the two tests under tests/unit and not conftest.py itself", out)
	}
	if !strings.Contains(errOut, "2 of 3 test files selected") {
		t.Errorf("conftest.py is not a test file to run:\n%s", errOut)
	}
}

func TestTestsADeletedSourceFileForcesTheFullSuiteAndADeletedTestDoesNot(t *testing.T) {
	dir := selectionProject(t)
	_, errOut, code := testsBoth(t, dir, "src/gone.ts")
	if code != 3 || !strings.Contains(errOut, "src/gone.ts") || !strings.Contains(errOut, "deleted") {
		t.Errorf("exit %d, stderr\n%s", code, errOut)
	}
	out, _, code := testsBoth(t, dir, "tests/gone.test.ts", "src/other.ts")
	if code != 0 || out != "tests/other.test.ts\n" {
		t.Errorf("a deleted test leaves nothing to run: exit %d, stdout %q", code, out)
	}
}

func TestTestsWhyNamesTheChangedFileEachTestReaches(t *testing.T) {
	out, _, code := testsBoth(t, selectionProject(t), "--why", "src/leaf.ts", "src/index.ts", "src/other.ts")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	want := "tests/leaf.test.ts  via src/index.ts, src/leaf.ts\ntests/other.test.ts  via src/other.ts\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

func TestTestsReadsTheListFromStdin(t *testing.T) {
	dir := selectionProject(t)
	in := filepath.Join(t.TempDir(), "changed.txt")
	if err := os.WriteFile(in, []byte("src/leaf.ts\r\n\nsrc/other.ts\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(in)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	saved := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = saved }()
	out, _, code := testsBoth(t, dir, "-")
	if code != 0 || out != "tests/leaf.test.ts\ntests/other.test.ts\n" {
		t.Errorf("exit %d, stdout %q", code, out)
	}
}

func TestTestsBaseReadsTheChangedFilesFromGit(t *testing.T) {
	dir := selectionProject(t)
	gitIn(t, dir, "init")
	gitIn(t, dir, "add", "--", ".")
	gitIn(t, dir, "commit", "-m", "base")
	gitIn(t, dir, "tag", "start")
	writeFiles(t, dir, map[string]string{"src/leaf.ts": "export const leaf = 3;\n"})
	gitIn(t, dir, "commit", "-am", "change the leaf")
	writeFiles(t, dir, map[string]string{"src/other.ts": "export const other = 4;\n"})

	out, errOut, code := testsBoth(t, dir, "--base", "start")
	if code != 0 || out != "tests/leaf.test.ts\n" {
		t.Errorf("committed changes only: exit %d, stdout %q, stderr\n%s", code, out, errOut)
	}
	out, errOut, code = testsBoth(t, dir, "--base", "start", "--uncommitted")
	if code != 0 || out != "tests/leaf.test.ts\ntests/other.test.ts\n" {
		t.Errorf("with --uncommitted: exit %d, stdout %q, stderr\n%s", code, out, errOut)
	}
	writeFiles(t, dir, map[string]string{"src/new.ts": "export const n = 5;\n", "tests/new.test.ts": "import { n } from '../src/new';\n"})
	out, _, code = testsBoth(t, dir, "--uncommitted")
	if code != 0 || out != "tests/new.test.ts\ntests/other.test.ts\n" {
		t.Errorf("--uncommitted alone reads untracked files too: exit %d, stdout %q", code, out)
	}
}

func TestTestsBaseRefusesAnUnknownRef(t *testing.T) {
	dir := selectionProject(t)
	gitIn(t, dir, "init")
	gitIn(t, dir, "add", "--", ".")
	gitIn(t, dir, "commit", "-m", "base")
	if _, _, code := testsBoth(t, dir, "--base", "no-such-ref"); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	if _, _, code := testsBoth(t, dir, "--base", "--output=x"); code != 2 {
		t.Errorf("a ref that reads as an option: exit %d, want 2", code)
	}
}

func TestTestsUsage(t *testing.T) {
	dir := selectionProject(t)
	for _, args := range [][]string{{dir}, {}, {dir, "--base", "HEAD", "src/leaf.ts"}} {
		if _, _, code := testsBoth(t, args...); code != 2 {
			t.Errorf("tests %v: exit %d, want 2", args, code)
		}
	}
}
