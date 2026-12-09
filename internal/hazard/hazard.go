// Package hazard puts the facts warpmap already measures beside the ones that
// say how a repo is set up for coding agents: which hot files an edit reaches
// furthest from, what guards the repo has, which instruction files an agent
// reads, and how many recent commits name an agent. It ranks and counts; it
// does not score.
package hazard

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/coverage"
	"github.com/dfedoryshchev/warpmap/internal/graph"
	"github.com/dfedoryshchev/warpmap/internal/metrics"
	"github.com/dfedoryshchev/warpmap/internal/trace"
)

// TrailerKey is the trailer an agent names itself in on a commit it helped write.
const TrailerKey = metrics.CoauthorTrailer

// Agent is a coding agent, known by the address its commits carry as author or
// in a TrailerKey trailer.
type Agent struct {
	Name  string
	Email string
}

// Agents are the coding agents counted. An app's `[bot]` suffix cannot tell an
// agent from dependabot, renovate or github-actions, so agents are listed by
// address and automation bots never are.
var Agents = []Agent{
	{"Claude Code", "noreply@anthropic.com"},
	{"Cursor", "cursoragent@cursor.com"},
	{"Devin", "158243242+devin-ai-integration[bot]@users.noreply.github.com"},
	{"GitHub Copilot coding agent", "198982749+copilot@users.noreply.github.com"},
}

// Top is how far down the hotspot ranking the hazard list goes.
const Top = 10

// Hazard is a hotspot with churn in the window, beside the shipped files that
// depend on it, whether a test runs it, and the agent commits that changed it.
type Hazard struct {
	File         string  `json:"file"`
	Rank         int     `json:"hotspot"`
	Score        float64 `json:"score"`
	Churn        int     `json:"churn"`
	Shipped      int     `json:"shipped_dependents"`
	Tested       string  `json:"tested"`
	AgentCommits int     `json:"agent_commits_at_least"`
}

type Guard struct {
	Name  string   `json:"name"`
	Found []string `json:"found"`
}

type Instruction struct {
	File  string `json:"file"`
	Bytes int64  `json:"bytes"`
}

// Shadow is an AGENTS.md Claude Code does not read by default, because By sits
// in its directory or above it without importing it.
type Shadow struct {
	File string `json:"file"`
	By   string `json:"by"`
}

// Footprint counts the commits in the window that name a known agent. Commits
// that leave no mark are not seen, so every count is a floor.
type Footprint struct {
	AtLeast    int            `json:"at_least"`
	InHotspots int            `json:"in_hotspots_at_least"`
	ByAgent    map[string]int `json:"by_agent"`
	Window     string         `json:"window"`
}

type Assessment struct {
	TestedBy     string        `json:"tested_by"`
	Hazards      []Hazard      `json:"hazards"`
	Guardrails   []Guard       `json:"guardrails"`
	Instructions []Instruction `json:"instruction_files"`
	Shadowed     []Shadow      `json:"agents_md_shadowed"`
	Footprint    Footprint     `json:"agent_footprint"`
}

// Input is what the caller has already read. Ran is the set of files a coverage
// report says ran, nil to go by the import edge; From names that report. Files
// are every ranked file, for the test count, and Docs the walked markdown and
// rule files, for the instruction files.
type Input struct {
	Dir      string
	Hotspots []metrics.Hotspot
	Graph    graph.Graph
	Ran      map[string]bool
	From     string
	Commits  []metrics.Commit
	Window   string
	Files    []string
	Docs     []string
}

func Assess(in Input) Assessment {
	a := Assessment{TestedBy: "imports", Hazards: []Hazard{}, Instructions: []Instruction{}, Shadowed: []Shadow{}}
	if in.From != "" {
		a.TestedBy = in.From
	}
	rel := func(f string) string {
		r, err := filepath.Rel(in.Dir, f)
		if err != nil {
			return filepath.ToSlash(f)
		}
		return filepath.ToSlash(r)
	}
	agentIn := map[string]int{}
	a.Footprint = Footprint{ByAgent: map[string]int{}, Window: in.Window}
	hot := map[string]bool{}
	for _, h := range in.Hotspots[:min(Top, len(in.Hotspots))] {
		hot[rel(h.File)] = h.Churn > 0
	}
	for _, c := range in.Commits {
		name := agentOf(c)
		if name == "" {
			continue
		}
		a.Footprint.AtLeast++
		a.Footprint.ByAgent[name]++
		touched := false
		for _, f := range c.Files {
			agentIn[f]++
			touched = touched || hot[f]
		}
		if touched {
			a.Footprint.InHotspots++
		}
	}

	untested, typesOnly := coverage.Split(in.Dir, in.Graph, in.Ran)
	status := map[string]string{}
	for _, f := range in.Graph.Files {
		status[f] = "tested"
	}
	for _, f := range untested {
		status[f] = "untested"
	}
	for _, f := range typesOnly {
		status[f] = "types only"
	}
	for i, h := range in.Hotspots[:min(Top, len(in.Hotspots))] {
		if h.Churn == 0 {
			continue
		}
		tested, ok := status[h.File]
		if !ok {
			tested = "not in the graph"
		}
		shipped, _ := trace.Split(in.Dir, trace.BlastRadius(in.Graph, h.File, 0))
		a.Hazards = append(a.Hazards, Hazard{rel(h.File), i + 1, h.Score, h.Churn, len(shipped), tested, agentIn[rel(h.File)]})
	}

	tests := 0
	for _, f := range in.Files {
		if coverage.IsTest(rel(f)) {
			tests++
		}
	}
	a.Guardrails = guardrails(in.Dir, tests)
	for _, f := range in.Docs {
		r := rel(f)
		base := path.Base(r)
		if base != "AGENTS.md" && base != "CLAUDE.md" && base != ".cursorrules" && !strings.HasSuffix("/"+r, "/.github/copilot-instructions.md") {
			continue
		}
		var size int64
		if fi, err := os.Stat(f); err == nil {
			size = fi.Size()
		}
		a.Instructions = append(a.Instructions, Instruction{r, size})
		if base == "AGENTS.md" {
			if by := shadowedBy(in.Dir, path.Dir(r)); by != "" {
				a.Shadowed = append(a.Shadowed, Shadow{r, by})
			}
		}
	}
	return a
}

func agentOf(c metrics.Commit) string {
	addrs := []string{c.Email}
	for _, v := range c.Coauthors {
		if i, j := strings.LastIndex(v, "<"), strings.LastIndex(v, ">"); i >= 0 && j > i {
			addrs = append(addrs, v[i+1:j])
		}
	}
	for _, addr := range addrs {
		for _, a := range Agents {
			if strings.EqualFold(strings.TrimSpace(addr), a.Email) {
				return a.Name
			}
		}
	}
	return ""
}

var guardFiles = []struct {
	name            string
	globs           []string
	pyprojectTables []string
}{
	{"ci config", []string{".github/workflows/*.yml", ".github/workflows/*.yaml", ".gitlab-ci.yml", ".circleci/config.yml", "azure-pipelines.yml", "Jenkinsfile", ".buildkite/pipeline.yml"}, nil},
	{"type config", []string{"tsconfig.json", "jsconfig.json", "mypy.ini", ".mypy.ini", "pyrightconfig.json"}, []string{"[tool.mypy", "[tool.pyright"}},
	{"lint config", []string{"eslint.config.*", ".eslintrc", ".eslintrc.*", "biome.json", "biome.jsonc", ".oxlintrc.json", "ruff.toml", ".ruff.toml", ".flake8", ".pylintrc", ".golangci.yml", ".golangci.yaml"}, []string{"[tool.ruff", "[tool.pylint"}},
}

// guardrails checks what sits at the root of dir: test files counted from the
// walk, then CI, type and lint config by file name.
func guardrails(dir string, tests int) []Guard {
	g := []Guard{{"tests", []string{}}}
	switch {
	case tests == 1:
		g[0].Found = append(g[0].Found, "1 test file")
	case tests > 1:
		g[0].Found = append(g[0].Found, fmt.Sprintf("%d test files", tests))
	}
	pyproject, _ := os.ReadFile(filepath.Join(dir, "pyproject.toml"))
	for _, gf := range guardFiles {
		found := []string{}
		for _, pat := range gf.globs {
			matches, _ := filepath.Glob(filepath.Join(dir, filepath.FromSlash(pat)))
			for _, m := range matches {
				if r, err := filepath.Rel(dir, m); err == nil {
					found = append(found, filepath.ToSlash(r))
				}
			}
		}
		for _, table := range gf.pyprojectTables {
			if bytes.Contains(pyproject, []byte("\n"+table)) || bytes.HasPrefix(pyproject, []byte(table)) {
				found = append(found, "pyproject.toml "+table+"]")
			}
		}
		g = append(g, Guard{gf.name, found})
	}
	return g
}

// shadowedBy names the file Claude Code reads in place of the AGENTS.md in
// relDir: a CLAUDE.md, .claude/CLAUDE.md or CLAUDE.local.md there or in a
// directory above it, up to dir. A CLAUDE.md beside it that imports it with an
// @AGENTS.md line clears it.
func shadowedBy(dir, relDir string) string {
	at := filepath.Join(dir, filepath.FromSlash(relDir))
	for _, f := range []string{"CLAUDE.md", ".claude/CLAUDE.md"} {
		if b, err := os.ReadFile(filepath.Join(at, filepath.FromSlash(f))); err == nil && imports(b, f) {
			return ""
		}
	}
	for d := relDir; ; d = path.Dir(d) {
		for _, f := range []string{"CLAUDE.md", ".claude/CLAUDE.md", "CLAUDE.local.md"} {
			p := path.Join(d, f)
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); err == nil {
				return p
			}
		}
		if d == "." || d == "/" {
			return ""
		}
	}
}

func imports(b []byte, from string) bool {
	want := map[string]bool{"@AGENTS.md": true, "@./AGENTS.md": true}
	if from == ".claude/CLAUDE.md" {
		want = map[string]bool{"@../AGENTS.md": true}
	}
	for _, line := range strings.Split(string(b), "\n") {
		if want[strings.TrimSpace(line)] {
			return true
		}
	}
	return false
}
