package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const fakeLCOV = "TN:\nSF:src/a.ts\nFN:1,a\nFNDA:1,a\nDA:1,1\nDA:2,0\nDA:3,1\nend_of_record\n"

// fakeRunner answers as a project's coverage command. It appends the way it was
// started to the log, then by mode writes an lcov report and exits 0 ("lcov") or
// 3 ("fail"), writes nothing ("none"), or sleeps until it is stopped ("sleep").
func fakeRunner(args []string, mode string) int {
	if log := os.Getenv("WARPMAP_FAKE_RUNNER_LOG"); log != "" {
		f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintln(f, strings.Join(append([]string{strings.TrimSuffix(filepath.Base(args[0]), ".exe")}, args[1:]...), " "))
			f.Close()
		}
	}
	switch mode {
	case "sleep":
		time.Sleep(2 * time.Minute)
		return 0
	case "none":
		return 0
	}
	if err := os.MkdirAll("coverage", 0o755); err != nil {
		return 2
	}
	if err := os.WriteFile(filepath.Join("coverage", "lcov.info"), []byte(fakeLCOV), 0o644); err != nil {
		return 2
	}
	if mode == "fail" {
		return 3
	}
	return 0
}

// installFakeRunner puts copies of this test binary first on PATH under each of
// names; it returns the log every start is written to.
func installFakeRunner(t *testing.T, mode string, names ...string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	for _, n := range names {
		if runtime.GOOS == "windows" {
			n += ".exe"
		}
		if err := os.WriteFile(filepath.Join(bin, n), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(t.TempDir(), "runner.log")
	t.Setenv("WARPMAP_FAKE_RUNNER", mode)
	t.Setenv("WARPMAP_FAKE_RUNNER_LOG", log)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func runnerLog(t *testing.T, log string) string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func scriptProject(t *testing.T, extra map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"package.json": `{"scripts": {"test": "vitest", "coverage": "vitest run --coverage"}}`,
		"src/a.ts":     "export function a() {\n  return 1;\n}\n",
	}
	for k, v := range extra {
		files[k] = v
	}
	writeFiles(t, dir, files)
	return dir
}

func TestCoverageRunReadsTheReportTheCommandWrote(t *testing.T) {
	dir := scriptProject(t, nil)
	log := installFakeRunner(t, "lcov", "npm")
	out, stderr, code := coverageBoth(t, dir, "--run")
	if code != 0 || !strings.HasPrefix(out, "lines: 2 of 3 ran (66.6%)\nfunctions: 1 of 1 ran (100.0%)\n") {
		t.Fatalf("coverage --run exited %d and printed\n%s\nstderr\n%s", code, out, stderr)
	}
	if got := runnerLog(t, log); got != "npm run coverage\n" {
		t.Fatalf("ran %q, want npm run coverage", got)
	}
	echo := `coverage: running npm run coverage (the package.json script "coverage")`
	if !strings.HasPrefix(stderr, echo+"\n") || !strings.Contains(stderr, "coverage: read from coverage/lcov.info (lcov)\n") {
		t.Fatalf("stderr does not echo the command first and name the report:\n%s", stderr)
	}
}

func TestCoverageWithoutRunStartsNothing(t *testing.T) {
	dir := scriptProject(t, nil)
	log := installFakeRunner(t, "lcov", "npm")
	_, stderr, code := coverageBoth(t, dir)
	if code != 1 || !strings.HasPrefix(stderr, "no coverage report at ") {
		t.Fatalf("coverage with no report exited %d, stderr %q; want 1 and the paths tried", code, stderr)
	}
	if got := runnerLog(t, log); got != "" {
		t.Fatalf("coverage without --run started %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "coverage", "lcov.info")); !os.IsNotExist(err) {
		t.Fatalf("a report appeared without --run: %v", err)
	}
}

func TestCoverageRunTimeoutStopsAHungCommand(t *testing.T) {
	dir := scriptProject(t, nil)
	installFakeRunner(t, "sleep", "npm")
	start := time.Now()
	_, stderr, code := coverageBoth(t, dir, "--run", "--timeout", "1s")
	if took := time.Since(start); took > 30*time.Second {
		t.Fatalf("--timeout 1s returned after %s", took)
	}
	if code != 1 || !strings.Contains(stderr, "coverage: stopped npm run coverage after 1s (--timeout); no report read\n") {
		t.Fatalf("exit %d, stderr\n%s", code, stderr)
	}
}

func TestCoverageRunReadsTheReportOfAFailingSuite(t *testing.T) {
	dir := scriptProject(t, nil)
	installFakeRunner(t, "fail", "npm")
	out, stderr, code := coverageBoth(t, dir, "--run")
	if code != 0 || !strings.HasPrefix(out, "lines: 2 of 3 ran") {
		t.Fatalf("exit %d, stdout\n%s\nstderr\n%s", code, out, stderr)
	}
	if !strings.Contains(stderr, "coverage: npm run coverage exited 3; reading the report it wrote\n") {
		t.Fatalf("stderr does not name the suite's exit code:\n%s", stderr)
	}
}

func TestCoverageRunSaysWhenTheCommandWroteNoReport(t *testing.T) {
	dir := scriptProject(t, nil)
	installFakeRunner(t, "none", "npm")
	_, stderr, code := coverageBoth(t, dir, "--run")
	if code != 1 || !strings.Contains(stderr, "coverage: npm run coverage exited 0 and wrote no report at coverage/lcov.info, ") {
		t.Fatalf("exit %d, stderr\n%s", code, stderr)
	}
}

func TestCoverageRunsTheConfiguredCommandThroughTheShell(t *testing.T) {
	dir := scriptProject(t, map[string]string{"warpmap.json": `{"coverage": {"command": "fakecov --suite \"a b\""}}`})
	log := installFakeRunner(t, "lcov", "fakecov", "npm")
	out, stderr, code := coverageBoth(t, dir, "--run")
	if code != 0 || !strings.HasPrefix(out, "lines: 2 of 3 ran") {
		t.Fatalf("a configured command exited %d, stdout\n%s\nstderr\n%s", code, out, stderr)
	}
	if got := runnerLog(t, log); got != "fakecov --suite a b\n" {
		t.Fatalf("ran %q, want the configured command and not the script", got)
	}
	shell := "sh -c"
	if runtime.GOOS == "windows" {
		shell = "cmd /c"
	}
	if want := `coverage: running fakecov --suite "a b" through ` + shell + " (coverage.command in warpmap.json)\n"; !strings.HasPrefix(stderr, want) {
		t.Fatalf("stderr does not start with %q, it reads\n%s", want, stderr)
	}
}

// warpmap.json comes with the repo it is pointed at, so the key alone must
// never start anything.
func TestCoverageConfiguredCommandWaitsForRun(t *testing.T) {
	dir := scriptProject(t, map[string]string{"warpmap.json": `{"coverage": {"command": "fakecov"}}`})
	log := installFakeRunner(t, "lcov", "fakecov", "npm")
	_, stderr, code := coverageBoth(t, dir)
	if code != 1 {
		t.Fatalf("coverage with a configured command and no report exited %d, want 1", code)
	}
	if got := runnerLog(t, log); got != "" {
		t.Fatalf("a configured command ran without --run: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "coverage", "lcov.info")); !os.IsNotExist(err) {
		t.Fatalf("a report appeared without --run: %v", err)
	}
	if want := "coverage: warpmap.json sets coverage.command; --run would run it\n"; !strings.HasPrefix(stderr, want) {
		t.Fatalf("stderr does not start with %q, it reads\n%s", want, stderr)
	}
}

func TestCoverageRunNamesAMissingRunnerAndTheCommand(t *testing.T) {
	dir := scriptProject(t, map[string]string{"package.json": `{"devDependencies": {"vitest": "^3.2.4"}}`})
	_, stderr, code := coverageBoth(t, dir, "--run")
	want := "coverage: node_modules/.bin/vitest is not there (install the project's dependencies first); would have run: node_modules/.bin/vitest run --coverage --coverage.reporter=lcov --coverage.reporter=json\n"
	if code != 1 || stderr != want {
		t.Fatalf("exit %d, stderr %q; want 1 and %q", code, stderr, want)
	}
}

func TestCoverageRunRefusesFrom(t *testing.T) {
	dir := scriptProject(t, nil)
	log := installFakeRunner(t, "lcov", "npm")
	if _, _, code := coverageBoth(t, dir, "--run", "--from", filepath.Join(dir, "package.json")); code != 2 {
		t.Fatalf("--run with --from exited %d, want 2", code)
	}
	if got := runnerLog(t, log); got != "" {
		t.Fatalf("started %q", got)
	}
}

func TestCoverageCommandDetection(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		path  []string
		want  string
	}{
		{"configured", map[string]string{"warpmap.json": `{"coverage": {"command": "make cov"}}`, "package.json": `{"scripts": {"coverage": "x"}}`}, nil, "make cov"},
		{"coverage script", map[string]string{"package.json": `{"scripts": {"test:coverage": "y", "coverage": "x"}}`}, []string{"npm"}, "npm run coverage"},
		{"test:coverage script", map[string]string{"package.json": `{"scripts": {"test:coverage": "y"}}`}, []string{"npm"}, "npm run test:coverage"},
		{"vitest", map[string]string{"package.json": `{"devDependencies": {"vitest": "^3.2.4"}}`}, []string{"node_modules/.bin/vitest"}, "node_modules/.bin/vitest run --coverage --coverage.reporter=lcov --coverage.reporter=json"},
		{"jest", map[string]string{"package.json": `{"dependencies": {"jest": "^30.0.0"}}`}, []string{"node_modules/.bin/jest"}, "node_modules/.bin/jest --coverage --coverageReporters=lcov --coverageReporters=json"},
		{"pytest-cov", map[string]string{"pyproject.toml": "[project.optional-dependencies]\ntest = [\"pytest\", \"pytest-cov\"]\n"}, []string{"pytest", "coverage"}, "pytest --cov --cov-report=xml"},
		{"coverage.py", map[string]string{"requirements.txt": "pytest\n"}, []string{"pytest", "coverage"}, "coverage run -m pytest, then coverage xml"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, c.files)
			old := findTool
			findTool = func(name string) (string, error) {
				for _, p := range c.path {
					if name == p || name == filepath.Join(dir, filepath.FromSlash(p)) {
						return name, nil
					}
				}
				return "", exec.ErrNotFound
			}
			t.Cleanup(func() { findTool = old })
			p, err := findCoverageCommand(dir, loadConfig(dir))
			if err != nil {
				t.Fatal(err)
			}
			if got := p.String(); got != c.want {
				t.Fatalf("found %q, want %q", got, c.want)
			}
		})
	}
}

func TestCoverageDetectionNamesWhatIsMissing(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"no npm", map[string]string{"package.json": `{"scripts": {"coverage": "x"}}`}, "npm is not on PATH; would have run: npm run coverage"},
		{"no pytest", map[string]string{"setup.cfg": "[options.extras_require]\ntest = pytest-cov\n"}, "pytest is not on PATH; would have run: pytest --cov --cov-report=xml"},
		{"no coverage.py", map[string]string{"pytest.ini": "[pytest]\n"}, "coverage is not on PATH; would have run: coverage run -m pytest, then coverage xml"},
		{"nothing", map[string]string{"src/a.ts": "export {};\n"}, "no coverage command found: set coverage.command in warpmap.json, or add a coverage script to package.json"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, c.files)
			old := findTool
			findTool = func(string) (string, error) { return "", exec.ErrNotFound }
			t.Cleanup(func() { findTool = old })
			_, err := findCoverageCommand(dir, loadConfig(dir))
			if err == nil || err.Error() != c.want {
				t.Fatalf("err %v, want %q", err, c.want)
			}
		})
	}
}

// the PATH probe is the one collect uses, so a test that swaps it out for
// collect swaps it out here too.
func TestCoverageDetectionUsesCollectsProbe(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"package.json": `{"scripts": {"coverage": "x"}}`})
	var asked []string
	old := findTool
	findTool = func(name string) (string, error) { asked = append(asked, name); return name, nil }
	t.Cleanup(func() { findTool = old })
	if _, err := findCoverageCommand(dir, loadConfig(dir)); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(asked, "npm") {
		t.Fatalf("findTool asked for %v, not npm", asked)
	}
}
