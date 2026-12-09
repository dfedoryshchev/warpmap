package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dfedoryshchev/warpmap/internal/hazard"
)

func hazardsBoth(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	stderr = captureStderr(t, func() int {
		stdout, code = captureStdout(t, func() int { return hazardsCmd(args) })
		return code
	})
	return stdout, stderr, code
}

func agentNamed(t *testing.T, name string) hazard.Agent {
	t.Helper()
	for _, a := range hazard.Agents {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("no known agent named %q", name)
	return hazard.Agent{}
}

// a repo whose hottest file is src/busy.ts, imported by src/use.ts; a second
// commit changes busy.ts with the message the caller gives.
func hazardRepo(t *testing.T, message ...string) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"src/busy.ts": strings.Repeat("if (x) { y(); }\n", 30),
		"src/use.ts":  "import { b } from './busy';\nexport const u = b;\n",
		"src/a.ts":    "export const a = 1;\n",
	})
	gitIn(t, dir, "init")
	gitIn(t, dir, "add", "--", "src")
	gitIn(t, dir, "commit", "-m", "add the project")
	writeFiles(t, dir, map[string]string{"src/busy.ts": strings.Repeat("if (x) { y(); }\n", 31)})
	gitIn(t, dir, "add", "--", "src")
	args := []string{"commit"}
	for _, m := range message {
		args = append(args, "-m", m)
	}
	gitIn(t, dir, args...)
	return dir
}

func TestHazardsCountAnAgentTrailerInTheTopHotspotAsAFloor(t *testing.T) {
	a := agentNamed(t, "Claude Code")
	dir := hazardRepo(t, "grow busy", hazard.TrailerKey+": "+a.Name+" <"+a.Email+">")
	out, _, code := hazardsBoth(t, dir)
	if code != 0 {
		t.Fatalf("exit %d, output\n%s", code, out)
	}
	for _, want := range []string{
		"at least 1 commit in the window names a known agent",
		"at least 1 of them changed a top hotspot",
		a.Name + " 1",
		"a floor, not a share",
		"squash merge",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in\n%s", want, out)
		}
	}
	line := lineFor(out, "src/busy.ts")
	if !strings.Contains(line, "#1 ") || !strings.Contains(line, "shipped=1 ") || !strings.Contains(line, "untested") || !strings.Contains(line, "agent>=1") {
		t.Errorf("want busy.ts ranked first with 1 shipped dependent, untested, at least 1 agent commit, got %q in\n%s", line, out)
	}
}

func TestHazardsCountNothingWhereNoTrailerSurvived(t *testing.T) {
	dir := hazardRepo(t, "grow busy (#12)")
	out, _, _ := hazardsBoth(t, dir)
	if !strings.Contains(out, "at least 0 commits in the window name a known agent") || !strings.Contains(out, "a floor, not a share") {
		t.Fatalf("want a floor of 0 with the floor wording, got\n%s", out)
	}
}

func TestHazardsCountAnAgentAppAuthorAndNotAnAutomationBot(t *testing.T) {
	dir := hazardRepo(t, "grow busy")
	devin := agentNamed(t, "Devin")
	writeFiles(t, dir, map[string]string{"src/a.ts": "export const a = 2;\n"})
	gitIn(t, dir, "add", "--", "src")
	gitIn(t, dir, "commit", "--author", "devin-ai-integration[bot] <"+devin.Email+">", "-m", "change a")
	writeFiles(t, dir, map[string]string{"src/a.ts": "export const a = 3;\n"})
	gitIn(t, dir, "add", "--", "src")
	gitIn(t, dir, "commit", "--author", "dependabot[bot] <49699333+dependabot[bot]@users.noreply.github.com>", "-m", "bump")
	out, _, _ := hazardsBoth(t, dir)
	if !strings.Contains(out, "at least 1 commit in the window names a known agent") || !strings.Contains(out, "Devin 1") {
		t.Fatalf("want the agent app counted once and the automation bot not at all, got\n%s", out)
	}
	if strings.Contains(out, "dependabot") {
		t.Fatalf("an automation bot was named:\n%s", out)
	}
}

func TestHazardsListTheGuardrailsThatAreMissing(t *testing.T) {
	dir := hazardRepo(t, "grow busy")
	out, _, _ := hazardsBoth(t, dir)
	for _, want := range []string{"ci config: absent", "lint config: absent", "type config: absent", "tests: absent"} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in\n%s", want, out)
		}
	}
	writeFiles(t, dir, map[string]string{
		".github/workflows/ci.yml": "on: push\n",
		"eslint.config.js":         "export default [];\n",
		"tsconfig.json":            "{}\n",
		"src/busy.test.ts":         "import './busy';\n",
	})
	out, _, _ = hazardsBoth(t, dir)
	for _, want := range []string{"ci config: .github/workflows/ci.yml", "lint config: eslint.config.js", "type config: tsconfig.json", "tests: 1 test file"} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in\n%s", want, out)
		}
	}
}

func TestHazardsSayWhenClaudeMDShadowsAgentsMD(t *testing.T) {
	dir := hazardRepo(t, "grow busy")
	writeFiles(t, dir, map[string]string{
		"AGENTS.md": "# rules\n",
		"CLAUDE.md": "# more rules\n",
	})
	out, _, _ := hazardsBoth(t, dir)
	if !strings.Contains(out, "AGENTS.md is not read by Claude Code by default: CLAUDE.md sits on its path with no @AGENTS.md line") {
		t.Fatalf("want the shadow reported, got\n%s", out)
	}
	if !strings.Contains(out, "AGENTS.md (8 bytes)") || !strings.Contains(out, "CLAUDE.md (13 bytes)") {
		t.Fatalf("want each instruction file listed with its size, got\n%s", out)
	}
	writeFiles(t, dir, map[string]string{"CLAUDE.md": "# more rules\n@AGENTS.md\n"})
	out, _, _ = hazardsBoth(t, dir)
	if strings.Contains(out, "is not read by Claude Code") {
		t.Fatalf("an @AGENTS.md import still reads as a shadow:\n%s", out)
	}
}

func TestHazardsSayWhenThereAreNoInstructionFiles(t *testing.T) {
	dir := hazardRepo(t, "grow busy")
	out, _, _ := hazardsBoth(t, dir)
	if !strings.Contains(out, "instruction files: none") {
		t.Fatalf("want no instruction files said, got\n%s", out)
	}
}

func TestHazardsJSON(t *testing.T) {
	a := agentNamed(t, "Cursor")
	dir := hazardRepo(t, "grow busy", hazard.TrailerKey+": "+a.Name+" <"+a.Email+">")
	writeFiles(t, dir, map[string]string{"AGENTS.md": "# rules\n", ".claude/CLAUDE.md": "# local\n"})
	out, _, code := hazardsBoth(t, dir, "--json")
	if code != 0 {
		t.Fatalf("exit %d, output\n%s", code, out)
	}
	var got hazard.Assessment
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not json: %v\n%s", err, out)
	}
	if len(got.Hazards) == 0 || got.Hazards[0].File != "src/busy.ts" || got.Hazards[0].AgentCommits != 1 {
		t.Errorf("want src/busy.ts first with 1 agent commit, got %+v", got.Hazards)
	}
	if got.Footprint.AtLeast != 1 || got.Footprint.InHotspots != 1 || got.Footprint.ByAgent["Cursor"] != 1 {
		t.Errorf("want a floor of 1, 1 in hotspots, by Cursor, got %+v", got.Footprint)
	}
	if len(got.Shadowed) != 1 || got.Shadowed[0].File != "AGENTS.md" || got.Shadowed[0].By != ".claude/CLAUDE.md" {
		t.Errorf("want AGENTS.md shadowed by .claude/CLAUDE.md, got %+v", got.Shadowed)
	}
}

func TestReportCarriesTheAgentHazards(t *testing.T) {
	a := agentNamed(t, "Claude Code")
	dir := hazardRepo(t, "grow busy", hazard.TrailerKey+": "+a.Name+" <"+a.Email+">")
	md, _ := captureStdout(t, func() int { return reportCmd([]string{dir}) })
	if !strings.Contains(md, "### where an agent edit is most likely to do damage") || !strings.Contains(md, "at least 1 commit in the window names a known agent") {
		t.Fatalf("want the hazard section in the report, got\n%s", md)
	}
	pack, _ := captureStdout(t, func() int { return reportCmd([]string{dir, "--json"}) })
	var got struct {
		Hazards *hazard.Assessment `json:"agent_hazards"`
	}
	if err := json.Unmarshal([]byte(pack), &got); err != nil || got.Hazards == nil || got.Hazards.Footprint.AtLeast != 1 {
		t.Fatalf("want agent_hazards in the pack with a floor of 1, got %v\n%s", err, pack)
	}
}
