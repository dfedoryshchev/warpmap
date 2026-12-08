package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func coverageBoth(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	stderr = captureStderr(t, func() int {
		stdout, code = captureStdout(t, func() int { return coverageCmd(args) })
		return code
	})
	return stdout, stderr, code
}

// a.ts ran 2 of its 10 lines, b.ts 1 of 2, types.ts has none to run; c.ts is
// not in the report, and the report names one file from another tree.
func coverageProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"src/a.ts":      "export const a = 1;\n",
		"src/b.ts":      "export function g() { return 2; }\n",
		"src/c.ts":      "export const c = 3;\n",
		"src/types.ts":  "export type T = number;\n",
		"src/a.test.ts": "import { a } from \"./a\";\ntest(\"a\", () => a);\n",
	})
	var lcov strings.Builder
	lcov.WriteString("TN:\nSF:" + filepath.Join(dir, "src", "a.ts") + "\nFN:1,a\nFNDA:1,a\nDA:1,1\nDA:2,1\n")
	for ln := 12; ln <= 18; ln++ {
		lcov.WriteString("DA:" + strconv.Itoa(ln) + ",0\n")
	}
	lcov.WriteString("DA:40,0\nend_of_record\n")
	lcov.WriteString("TN:\nSF:./src/b.ts\nFN:1,g\nFNDA:0,g\nDA:1,1\nDA:2,0\nend_of_record\n")
	lcov.WriteString("TN:\nSF:src/types.ts\nLF:0\nLH:0\nend_of_record\n")
	lcov.WriteString("TN:\nSF:../elsewhere/x.ts\nDA:1,1\nend_of_record\n")
	writeFiles(t, dir, map[string]string{"coverage/lcov.info": lcov.String()})
	return dir
}

func TestCoveragePrintsTotalsAndTheLinesThatNeverRan(t *testing.T) {
	dir := coverageProject(t)
	out, stderr, code := coverageBoth(t, dir)
	want := "lines: 3 of 12 ran (25.0%)\n" +
		"functions: 1 of 2 ran (50.0%)\n" +
		"3 files in the report, the most lines that never ran first:\n" +
		"  covered=20.0%  uncovered=8    src/a.ts  never ran: 12-18, 40\n" +
		"  covered=50.0%  uncovered=1    src/b.ts  never ran: 2\n" +
		"  src/types.ts  (types only, checked by the compiler)\n" +
		"1 file in the report is outside the analysed files, not in the totals: ../elsewhere/x.ts\n" +
		"1 analysed source file is not in the report, not in the totals: src/c.ts\n"
	if code != 0 || out != want {
		t.Fatalf("coverage exited %d and printed\n%swant 0 and\n%s", code, out, want)
	}
	if want := "coverage: read from coverage/lcov.info (lcov)\n"; stderr != want {
		t.Fatalf("stderr %q, want %q", stderr, want)
	}
}

func TestCoverageJSONCarriesEveryFile(t *testing.T) {
	dir := coverageProject(t)
	out, _, code := coverageBoth(t, dir, "--json", "-n", "1")
	if code != 0 {
		t.Fatalf("coverage --json exited %d", code)
	}
	for _, want := range []string{
		`"from": "coverage/lcov.info"`,
		`"format": "lcov"`,
		`"lines": {
    "hit": 3,
    "found": 12
  }`,
		`"file": "src/b.ts"`,
		`"uncovered": [
        "12-18",
        "40"
      ]`,
		`"types_only": true`,
		`"outside": [
    "../elsewhere/x.ts"
  ]`,
		`"unreported": [
    "src/c.ts"
  ]`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("coverage --json does not carry\n%s\nin\n%s", want, out)
		}
	}
}

func TestCoverageNamesThePathsItTriedWithoutAReport(t *testing.T) {
	out, stderr, code := coverageBoth(t, chainProject(t))
	want := "no coverage report at coverage/lcov.info, lcov.info, coverage/coverage-final.json, coverage.xml or cobertura.xml; testgap and risk read the import edge instead (structural)\n"
	if code != 1 || out != "" || stderr != want {
		t.Fatalf("exit %d, stdout %q, stderr %q; want 1, nothing, %q", code, out, stderr, want)
	}
}

func TestCoverageReadsTheReportNamedByFrom(t *testing.T) {
	dir := chainProject(t)
	report := filepath.Join(t.TempDir(), "cov.xml")
	body := `<coverage><sources><source>/ci/checkout</source></sources><packages><package><classes>
<class filename="src/a.ts"><lines><line number="1" hits="1"/><line number="2" hits="1"/></lines></class>
<class filename="src/c.ts"><lines><line number="1" hits="0"/></lines></class>
</classes></package></packages></coverage>`
	if err := os.WriteFile(report, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	out, stderr, code := coverageBoth(t, dir, "--from", report)
	if code != 0 || !strings.HasPrefix(out, "lines: 2 of 3 ran (66.6%)\n") || !strings.Contains(out, "src/c.ts  never ran: 1\n") {
		t.Fatalf("exit %d, printed\n%s", code, out)
	}
	if want := "coverage: read from " + report + " (cobertura)\n"; stderr != want {
		t.Fatalf("stderr %q, want %q", stderr, want)
	}

	missing := filepath.Join(t.TempDir(), "missing.info")
	if _, stderr, code := coverageBoth(t, dir, "--from", missing); code != 2 || !strings.Contains(stderr, missing) {
		t.Fatalf("a --from file that is not there: exit %d, stderr %q; want 2 naming it", code, stderr)
	}
}

func TestCoverageRefusesAReportThatNamesNoAnalysedFile(t *testing.T) {
	dir := chainProject(t)
	writeFiles(t, dir, map[string]string{"coverage/lcov.info": "SF:/ci/checkout/app/src/a.ts\nDA:1,1\nend_of_record\n"})
	out, stderr, code := coverageBoth(t, dir)
	if code != 1 || out != "" || stderr != "coverage/lcov.info names 1 files, none of them in the analysed tree\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, stderr)
	}
}

func TestCoverageNamesAReportItCannotRead(t *testing.T) {
	dir := chainProject(t)
	writeFiles(t, dir, map[string]string{"coverage/coverage-final.json": `{"total": {"lines": {"pct": 60}}}`})
	_, stderr, code := coverageBoth(t, dir)
	if code != 1 || stderr != "coverage/coverage-final.json: total: no statementMap\n" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

// a.ts is the hottest file and every line of it ran; b.ts is second and line 2
// never ran. core.ts has three shipped dependents and every line ran; dep.ts
// has two and line 1 never ran.
func exposureProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"src/a.ts":    strings.Repeat("if (x) { y(); }\n", 20),
		"src/b.ts":    strings.Repeat("if (x) { y(); }\n", 10),
		"src/core.ts": "export const core = 1;\n",
		"src/dep.ts":  "export const dep = 1;\nexport const two = 2;\n",
		"src/u1.ts":   "import { core } from \"./core\";\nimport { dep } from \"./dep\";\n",
		"src/u2.ts":   "import { core } from \"./core\";\nimport { dep } from \"./dep\";\n",
		"src/u3.ts":   "import { core } from \"./core\";\n",
	})
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "src")
	gitIn(t, dir, "commit", "-q", "-m", "init")
	for i, e := range []struct {
		file     string
		branches int
	}{{"src/a.ts", 20}, {"src/b.ts", 10}, {"src/a.ts", 20}} {
		writeFiles(t, dir, map[string]string{e.file: strings.Repeat("if (x) { y(); }\n", e.branches) + "// " + strconv.Itoa(i) + "\n"})
		gitIn(t, dir, "commit", "-q", "-am", "edit "+strconv.Itoa(i))
	}
	var lcov strings.Builder
	record := func(file string, hits ...int) {
		lcov.WriteString("SF:" + file + "\n")
		for i, n := range hits {
			lcov.WriteString("DA:" + strconv.Itoa(i+1) + "," + strconv.Itoa(n) + "\n")
		}
		lcov.WriteString("end_of_record\n")
	}
	record("src/a.ts", 1, 1, 1, 1)
	record("src/b.ts", 1, 0, 1, 1)
	record("src/core.ts", 1)
	record("src/dep.ts", 0, 1)
	record("src/u1.ts", 1, 1)
	record("src/u2.ts", 1, 1)
	record("src/u3.ts", 1)
	writeFiles(t, dir, map[string]string{"coverage/lcov.info": lcov.String()})
	return dir
}

func TestCoverageHotPutsTheHottestUncoveredFileFirst(t *testing.T) {
	dir := exposureProject(t)
	out, _, code := coverageBoth(t, dir, "--hot")
	if code != 0 {
		t.Fatalf("coverage --hot exited %d", code)
	}
	_, hot, ok := strings.Cut(out, "hot files with lines that never ran, the hottest first:\n")
	if !ok {
		t.Fatalf("coverage --hot printed no hot section:\n%s", out)
	}
	lines := strings.Split(strings.TrimRight(hot, "\n"), "\n")
	if !strings.HasPrefix(lines[0], "  #2 ") || !strings.HasSuffix(lines[0], "covered=75.0%  src/b.ts  never ran: 2") || !strings.Contains(lines[0], "churn=2") {
		t.Fatalf("first hot row %q, want src/b.ts at #2 with churn and its covered share", lines[0])
	}
	if strings.Contains(out, "src/a.ts") {
		t.Fatalf("the hottest file ran every line and is still listed:\n%s", out)
	}
	if strings.Contains(out, "the most lines that never ran first") {
		t.Fatalf("--hot printed the per-file list too:\n%s", out)
	}
}

func TestCoverageWideLeavesOutAWideFileEveryLineOfWhichRan(t *testing.T) {
	dir := exposureProject(t)
	out, _, code := coverageBoth(t, dir, "--wide")
	if code != 0 {
		t.Fatalf("coverage --wide exited %d", code)
	}
	_, wide, ok := strings.Cut(out, "wide-reach files with lines that never ran, the most shipped dependents first:\n")
	if !ok {
		t.Fatalf("coverage --wide printed no wide section:\n%s", out)
	}
	if want := "  shipped=2   covered=50.0%  src/dep.ts  never ran: 1\n"; wide != want {
		t.Fatalf("wide section\n%swant\n%s", wide, want)
	}
}

func TestCoverageJSONCarriesTheHotAndWideLists(t *testing.T) {
	dir := exposureProject(t)
	out, _, code := coverageBoth(t, dir, "--hot", "--wide", "--json")
	if code != 0 {
		t.Fatalf("coverage --json exited %d", code)
	}
	for _, want := range []string{`"hot": [`, `"rank": 2`, `"file": "src/b.ts"`, `"wide": [`, `"shipped": 2`, `"file": "src/dep.ts"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("coverage --hot --wide --json does not carry %s in\n%s", want, out)
		}
	}
	if plain, _, _ := coverageBoth(t, dir, "--json"); strings.Contains(plain, `"hot"`) || strings.Contains(plain, `"wide"`) {
		t.Fatalf("--json without --hot or --wide carries the lists:\n%s", plain)
	}
}

func TestCoverageWarnsWhenTheReportIsOlderThanTheLastCommit(t *testing.T) {
	dir := coverageProject(t)
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "src")
	gitIn(t, dir, "commit", "-q", "-m", "init")
	report := filepath.Join(dir, "coverage", "lcov.info")

	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(report, old, old); err != nil {
		t.Fatal(err)
	}
	_, stderr, code := coverageBoth(t, dir)
	want := "coverage: coverage/lcov.info was written 2001-01-01 00:00 UTC, before the latest commit to a file it covers ("
	if code != 0 || !strings.Contains(stderr, want) || !strings.Contains(stderr, "); its lines may not match the code, rerun the suite\n") {
		t.Fatalf("exit %d, stderr %q; want 0 and a line starting %q", code, stderr, want)
	}

	fresh := time.Now().Add(time.Hour)
	if err := os.Chtimes(report, fresh, fresh); err != nil {
		t.Fatal(err)
	}
	if _, stderr, _ := coverageBoth(t, dir); strings.Contains(stderr, "was written") {
		t.Fatalf("a report newer than every commit was warned about: %q", stderr)
	}
}
