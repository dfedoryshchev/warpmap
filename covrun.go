package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dfedoryshchev/warpmap/internal/config"
	"github.com/dfedoryshchev/warpmap/internal/covreport"
)

// suiteCommand is the command `coverage --run` starts: a configured line for
// the platform shell, or one or more argv steps found in the project.
type suiteCommand struct {
	shell string
	steps [][]string
	shown [][]string
	from  string
}

func (p suiteCommand) String() string {
	if p.shell != "" {
		return p.shell
	}
	var parts []string
	for _, s := range p.shown {
		parts = append(parts, strings.Join(s, " "))
	}
	return strings.Join(parts, ", then ")
}

var pythonMarkers = []string{"pyproject.toml", "setup.py", "setup.cfg", "pytest.ini", "tox.ini", "conftest.py"}

var pytestCovFiles = []string{"pyproject.toml", "setup.py", "setup.cfg", "tox.ini", "Pipfile"}

// findCoverageCommand finds the command that writes the project's coverage report.
// A missing runner is an error naming it and the command it would have run.
func findCoverageCommand(dir string, cfg config.Config) (suiteCommand, error) {
	if line := strings.TrimSpace(cfg.Coverage.Command); line != "" {
		return suiteCommand{shell: line, from: "coverage.command in " + config.FileName}, nil
	}
	tool := func(name string, args ...string) (suiteCommand, error) {
		shown := append([]string{name}, args...)
		bin, err := findTool(name)
		if err != nil {
			return suiteCommand{}, fmt.Errorf("%s is not on PATH; would have run: %s", name, strings.Join(shown, " "))
		}
		return suiteCommand{steps: [][]string{append([]string{bin}, args...)}, shown: [][]string{shown}}, nil
	}

	var pkg struct {
		Scripts         map[string]string `json:"scripts"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if b, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		if err := json.Unmarshal(b, &pkg); err != nil {
			return suiteCommand{}, fmt.Errorf("package.json: %w", err)
		}
	}
	for _, s := range []string{"coverage", "test:coverage"} {
		if _, ok := pkg.Scripts[s]; ok {
			p, err := tool("npm", "run", s)
			p.from = fmt.Sprintf("the package.json script %q", s)
			return p, err
		}
	}
	runners := []struct {
		name string
		args []string
	}{
		{"vitest", []string{"run", "--coverage", "--coverage.reporter=lcov", "--coverage.reporter=json"}},
		{"jest", []string{"--coverage", "--coverageReporters=lcov", "--coverageReporters=json"}},
	}
	for _, r := range runners {
		_, dep := pkg.Dependencies[r.name]
		_, dev := pkg.DevDependencies[r.name]
		if !dep && !dev {
			continue
		}
		local := "node_modules/.bin/" + r.name
		shown := append([]string{local}, r.args...)
		bin, err := findTool(filepath.Join(dir, filepath.FromSlash(local)))
		if err != nil {
			return suiteCommand{}, fmt.Errorf("%s is not there (install the project's dependencies first); would have run: %s", local, strings.Join(shown, " "))
		}
		return suiteCommand{steps: [][]string{append([]string{bin}, r.args...)}, shown: [][]string{shown}, from: r.name + " in package.json"}, nil
	}

	if !anyFile(dir, pythonMarkers) && !anyGlob(dir, "requirements*.txt") {
		return suiteCommand{}, errors.New("no coverage command found: set coverage.command in warpmap.json, or add a coverage script to package.json")
	}
	if namesPytestCov(dir) {
		p, err := tool("pytest", "--cov", "--cov-report=xml")
		p.from = "pytest-cov named in the project's python config"
		return p, err
	}
	run := []string{"coverage", "run", "-m", "pytest"}
	xml := []string{"coverage", "xml"}
	bin, err := findTool("coverage")
	if err != nil {
		return suiteCommand{}, fmt.Errorf("coverage is not on PATH; would have run: %s, then %s", strings.Join(run, " "), strings.Join(xml, " "))
	}
	return suiteCommand{
		steps: [][]string{append([]string{bin}, run[1:]...), append([]string{bin}, xml[1:]...)},
		shown: [][]string{run, xml},
		from:  "a python project without pytest-cov named",
	}, nil
}

func anyFile(dir string, names []string) bool {
	for _, n := range names {
		if fi, err := os.Stat(filepath.Join(dir, n)); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}

func anyGlob(dir, pattern string) bool {
	m, _ := filepath.Glob(filepath.Join(dir, pattern))
	return len(m) > 0
}

func namesPytestCov(dir string) bool {
	files := append([]string{}, pytestCovFiles...)
	m, _ := filepath.Glob(filepath.Join(dir, "requirements*.txt"))
	for _, p := range m {
		files = append(files, filepath.Base(p))
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err == nil && strings.Contains(strings.ToLower(string(b)), "pytest-cov") {
			return true
		}
	}
	return false
}

// runCoverage starts p in dir with the suite's output on stderr, so
// stdout stays the coverage summary. It returns the first step's exit code, and
// false when nothing worth reading can follow.
func runCoverage(dir string, p suiteCommand, timeout time.Duration) (int, bool) {
	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var cmds []*exec.Cmd
	if p.shell != "" {
		cmds = append(cmds, shellCommand(ctx, p.shell))
	} else {
		for _, s := range p.steps {
			cmds = append(cmds, exec.CommandContext(ctx, s[0], s[1:]...))
		}
	}
	suiteCode := 0
	for i, cmd := range cmds {
		cmd.Dir = dir
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		stopGroup(cmd)
		err := cmd.Run()
		if ctx.Err() == context.DeadlineExceeded {
			fmt.Fprintf(os.Stderr, "coverage: stopped %s after %s (--timeout); no report read\n", p, timeout)
			return 0, false
		}
		var exit *exec.ExitError
		switch {
		case errors.As(err, &exit):
			if i == 0 {
				suiteCode = exit.ExitCode()
			}
		case err != nil:
			fmt.Fprintf(os.Stderr, "coverage: could not start %s: %v\n", p, err)
			return 0, false
		}
	}
	return suiteCode, true
}

// runCoverageCommand runs the project's coverage command and says what it left
// behind: 0 when there is a fresh report to read, else the command's exit code.
func runCoverageCommand(dir string, cfg config.Config, timeout time.Duration) int {
	p, err := findCoverageCommand(dir, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "coverage: %v\n", err)
		return 1
	}
	via := ""
	if p.shell != "" {
		via = " through " + shellName
	}
	fmt.Fprintf(os.Stderr, "coverage: running %s%s (%s)\n", p, via, p.from)
	// a report's time can be rounded down by the file system, so a fresh one
	// may read as written a moment before the run began.
	start := time.Now().Add(-2 * time.Second)
	code, ok := runCoverage(dir, p, timeout)
	if !ok {
		return 1
	}
	switch path, fresh := firstReport(dir, start); {
	case path == "":
		fmt.Fprintf(os.Stderr, "coverage: %s exited %d and wrote no report at %s\n", p, code, covreport.Tried())
		return 1
	case !fresh:
		fmt.Fprintf(os.Stderr, "coverage: %s exited %d and did not rewrite %s, the first report looked for; it is not read\n", p, code, path)
		return 1
	}
	if code != 0 {
		fmt.Fprintf(os.Stderr, "coverage: %s exited %d; reading the report it wrote\n", p, code)
	}
	return 0
}

func reportPresent(dir string) bool {
	path, _ := firstReport(dir, time.Time{})
	return path != ""
}

// firstReport names the report coverage reads, and whether it was written
// after start.
func firstReport(dir string, start time.Time) (string, bool) {
	for _, c := range covreport.Candidates {
		fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(c)))
		if err != nil || fi.IsDir() {
			continue
		}
		return c, !fi.ModTime().Before(start)
	}
	return "", false
}
