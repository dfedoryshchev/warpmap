package hazard

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dfedoryshchev/warpmap/internal/metrics"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestANestedAgentsMDIsShadowedByAClaudeMDAboveIt(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"CLAUDE.md": "# root\n", "pkg/AGENTS.md": "# pkg\n", "lib/AGENTS.md": "# lib\n", "lib/CLAUDE.md": "@AGENTS.md\n"})
	if by := shadowedBy(dir, "pkg"); by != "CLAUDE.md" {
		t.Errorf("pkg/AGENTS.md: want shadowed by CLAUDE.md, got %q", by)
	}
	if by := shadowedBy(dir, "lib"); by != "" {
		t.Errorf("lib/AGENTS.md is imported beside it, got shadowed by %q", by)
	}
}

func TestALocalClaudeFileShadowsAgentsMD(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"AGENTS.md": "# rules\n", "CLAUDE.local.md": "# mine\n"})
	if by := shadowedBy(dir, "."); by != "CLAUDE.local.md" {
		t.Errorf("want shadowed by CLAUDE.local.md, got %q", by)
	}
}

func TestPyprojectTablesCountAsConfig(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"pyproject.toml": "[project]\nname = \"x\"\n\n[tool.ruff.lint]\nselect = [\"E\"]\n"})
	for _, g := range guardrails(dir, 0) {
		if g.Name == "lint config" && (len(g.Found) != 1 || g.Found[0] != "pyproject.toml [tool.ruff]") {
			t.Errorf("want the ruff table found, got %v", g.Found)
		}
		if g.Name == "type config" && len(g.Found) != 0 {
			t.Errorf("want no type config, got %v", g.Found)
		}
	}
}

func TestOnlyListedAgentsCount(t *testing.T) {
	for _, tc := range []struct {
		c    metrics.Commit
		want string
	}{
		{metrics.Commit{Email: "198982749+Copilot@users.noreply.github.com"}, "GitHub Copilot coding agent"},
		{metrics.Commit{Email: "a@example.com", Coauthors: []string{"Cursor Agent <cursoragent@cursor.com>"}}, "Cursor"},
		{metrics.Commit{Email: "29139614+renovate[bot]@users.noreply.github.com"}, ""},
		{metrics.Commit{Email: "a@example.com", Coauthors: []string{"Ben <b@example.com>"}}, ""},
	} {
		if got := agentOf(tc.c); got != tc.want {
			t.Errorf("%+v: want %q, got %q", tc.c, tc.want, got)
		}
	}
}
