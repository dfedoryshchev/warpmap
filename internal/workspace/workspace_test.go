package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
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

func checkPackages(t *testing.T, w Workspace, want map[string]string) {
	t.Helper()
	for file, pkg := range want {
		if got := w.Package(file); got != pkg {
			t.Errorf("Package(%q) = %q, want %q", file, got, pkg)
		}
	}
}

func TestPackageJSONWorkspacesNameThePackageRoots(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"package.json":               `{"name": "root", "workspaces": ["packages/*", "apps/web"]}`,
		"packages/core/package.json": `{"name": "core"}`,
		"packages/core/src/a.ts":     "",
		"packages/ui/package.json":   `{"name": "ui"}`,
		"packages/ui/src/deep/b.tsx": "",
		"packages/notes/readme.ts":   "",
		"apps/web/package.json":      `{"name": "web"}`,
		"apps/web/main.ts":           "",
		"apps/admin/package.json":    `{"name": "admin"}`,
		"apps/admin/main.ts":         "",
		"scripts/release.ts":         "",
	})
	w := Load(dir)
	if !w.Found() {
		t.Fatal("a package.json with workspaces read as no workspace")
	}
	checkPackages(t, w, map[string]string{
		"packages/core/src/a.ts":     "packages/core",
		"packages/ui/src/deep/b.tsx": "packages/ui",
		"apps/web/main.ts":           "apps/web",
		// matches no glob, or matches one but holds no package.json
		"apps/admin/main.ts":       "",
		"packages/notes/readme.ts": "",
		"scripts/release.ts":       "",
	})
}

func TestYarnObjectFormAndDoubleStarGlobs(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"package.json":                       `{"workspaces": {"packages": ["packages/**/*"], "nohoist": ["**/x"]}}`,
		"packages/@scope/core/package.json":  `{}`,
		"packages/@scope/core/src/a.ts":      "",
		"packages/plain/package.json":        `{}`,
		"packages/plain/a.ts":                "",
		"packages/plain/nested/package.json": `{}`,
		"packages/plain/nested/b.ts":         "",
	})
	checkPackages(t, Load(dir), map[string]string{
		"packages/@scope/core/src/a.ts": "packages/@scope/core",
		"packages/plain/a.ts":           "packages/plain",
		// the deepest package a file sits in owns it
		"packages/plain/nested/b.ts": "packages/plain/nested",
	})
}

func TestPnpmWorkspaceYamlAndItsExclusions(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"package.json": `{"name": "root"}`,
		"pnpm-workspace.yaml": "packages:\n  - 'packages/*'\n  - \"tooling/*\"\n  - www # the site\n  - '!packages/legacy'\n" +
			"catalog:\n  - 'not/a/glob'\n",
		"packages/server/package.json": `{}`,
		"packages/server/src/a.ts":     "",
		"packages/legacy/package.json": `{}`,
		"packages/legacy/a.ts":         "",
		"tooling/release/package.json": `{}`,
		"tooling/release/a.ts":         "",
		"www/package.json":             `{}`,
		"www/src/page.tsx":             "",
		"not/a/glob/package.json":      `{}`,
		"not/a/glob/a.ts":              "",
	})
	checkPackages(t, Load(dir), map[string]string{
		"packages/server/src/a.ts": "packages/server",
		"tooling/release/a.ts":     "tooling/release",
		"www/src/page.tsx":         "www",
		"packages/legacy/a.ts":     "",
		"not/a/glob/a.ts":          "",
	})
}

func TestAProjectWithNoWorkspaceIsNotOne(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"package.json": `{"name": "single", "dependencies": {"react": "^19"}}`,
		"src/a.ts":     "",
	})
	if w := Load(dir); w.Found() {
		t.Fatal("a package.json without workspaces read as a workspace")
	}
	if w := Load(t.TempDir()); w.Found() {
		t.Fatal("a directory with no manifest read as a workspace")
	}
}
