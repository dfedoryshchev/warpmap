package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// installFakeGit puts a copy of this test binary first on PATH under the name
// git; every run of it appends a line to the returned marker file. None of the
// trees below is a real repository, so nothing else answers for git.
func installFakeGit(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	name := "git"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), b, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "git-ran")
	t.Setenv("WARPMAP_FAKE_GIT", marker)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return marker
}

func fakeGit(marker string) int {
	f, err := os.OpenFile(marker, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		f.WriteString(strings.Join(os.Args[1:], " ") + "\n")
		f.Close()
	}
	return 128
}

// gitDirTree is a project of two source files plus the given git metadata,
// written by hand.
func gitDirTree(t *testing.T, meta map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"src/a.ts": "import { b } from './b';\nexport const a = () => (b ? 1 : 2);\n",
		"src/b.ts": "export const b = true;\n",
	}
	for k, v := range meta {
		files[k] = v
	}
	writeFiles(t, dir, files)
	return dir
}

func hotspotsWithCode(t *testing.T, dir string) (stderr string, code int) {
	t.Helper()
	stderr = captureStderr(t, func() int {
		_, code = captureStdout(t, func() int { return hotspotsCmd([]string{dir}) })
		return code
	})
	return stderr, code
}

func assertGitSkipped(t *testing.T, dir, marker, why string) {
	t.Helper()
	stderr, code := hotspotsWithCode(t, dir)
	if b, err := os.ReadFile(marker); err == nil {
		t.Fatalf("git was started:\n%s", b)
	}
	if code != 0 {
		t.Fatalf("hotspots exited %d, want 0; stderr:\n%s", code, stderr)
	}
	var lines []string
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, "git: ") {
			lines = append(lines, l)
		}
	}
	if len(lines) != 1 || !strings.Contains(lines[0], why) {
		t.Fatalf("want one stderr line naming %q, got %q in:\n%s", why, lines, stderr)
	}
}

func assertGitRan(t *testing.T, dir, marker string) {
	t.Helper()
	stderr, code := hotspotsWithCode(t, dir)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("git was not started; stderr:\n%s", stderr)
	}
	if code != 0 {
		t.Fatalf("hotspots exited %d, want 0; stderr:\n%s", code, stderr)
	}
	if strings.Contains(stderr, "git: ") {
		t.Fatalf("git was refused on an ordinary repo:\n%s", stderr)
	}
}

// localGitDir is the least a hand-written git directory holds.
func localGitDir(prefix string) map[string]string {
	return map[string]string{
		prefix + "HEAD":               "ref: refs/heads/main\n",
		prefix + "config":             "[core]\n\trepositoryformatversion = 0\n",
		prefix + "objects/info/.keep": "",
		prefix + "refs/heads/.keep":   "",
	}
}

func TestGitIsNotStartedWhenTheGitFileNamesANetworkShare(t *testing.T) {
	for _, target := range []string{`//127.0.0.1/none/x`, `\\127.0.0.1\none\x`} {
		t.Run(target, func(t *testing.T) {
			marker := installFakeGit(t)
			dir := gitDirTree(t, map[string]string{".git": "gitdir: " + target + "\n"})
			assertGitSkipped(t, dir, marker, "network path")
		})
	}
}

func TestGitIsNotStartedWhenCommondirNamesANetworkShare(t *testing.T) {
	marker := installFakeGit(t)
	meta := localGitDir(".git/")
	meta[".git/commondir"] = "//127.0.0.1/none/x\r\n"
	assertGitSkipped(t, gitDirTree(t, meta), marker, "network path")
}

func TestGitIsNotStartedWhenAlternatesNameANetworkShare(t *testing.T) {
	marker := installFakeGit(t)
	meta := localGitDir(".git/")
	meta[".git/objects/info/alternates"] = "# borrowed objects\n//127.0.0.1/none/x/objects\n"
	assertGitSkipped(t, gitDirTree(t, meta), marker, "network path")
}

func TestGitIsNotStartedWhenCommondirPointsOutsideTheRepo(t *testing.T) {
	marker := installFakeGit(t)
	elsewhere := t.TempDir()
	meta := localGitDir(".git/")
	meta[".git/commondir"] = elsewhere + "\n"
	assertGitSkipped(t, gitDirTree(t, meta), marker, "outside")
}

func TestGitStillRunsOnAPlainRepo(t *testing.T) {
	marker := installFakeGit(t)
	assertGitRan(t, gitDirTree(t, localGitDir(".git/")), marker)
}

func TestGitStillRunsInASubmoduleAndAWorktreeWithRelativePaths(t *testing.T) {
	t.Run("submodule", func(t *testing.T) {
		marker := installFakeGit(t)
		meta := localGitDir(".git/")
		for k, v := range localGitDir(".git/modules/sub/") {
			meta[k] = v
		}
		meta["sub/.git"] = "gitdir: ../.git/modules/sub\n"
		meta["sub/c.ts"] = "export const c = 1;\n"
		root := gitDirTree(t, meta)
		assertGitRan(t, filepath.Join(root, "sub"), marker)
	})
	t.Run("worktree", func(t *testing.T) {
		marker := installFakeGit(t)
		meta := localGitDir("main/.git/")
		meta["main/.git/worktrees/wt/HEAD"] = "ref: refs/heads/wt\n"
		meta["main/.git/worktrees/wt/commondir"] = "../..\n"
		meta["main/.git/worktrees/wt/gitdir"] = "../../../wt/.git\n"
		meta["wt/.git"] = "gitdir: ../main/.git/worktrees/wt\n"
		meta["wt/c.ts"] = "export const c = 1;\n"
		root := gitDirTree(t, meta)
		assertGitRan(t, filepath.Join(root, "wt"), marker)
	})
}
