package metrics

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func commitFiles(t *testing.T, repo, msg string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "-c", "user.name=Ada", "-c", "user.email=a@example.com", "commit", "-m", msg)
}

// churn reads one count per file per commit, a rename against the new path, and
// only the commits that touched the directory asked about, keyed relative to it.
func TestGitChurnCountsOnePerFilePerCommit(t *testing.T) {
	repo := t.TempDir()
	initRepo(t, repo)
	commitFiles(t, repo, "one", map[string]string{"pkg/a.ts": "a\n", "pkg/x/old.ts": "o\no\no\no\no\n", "top.ts": "t\n"})
	commitFiles(t, repo, "two", map[string]string{"pkg/a.ts": "a2\n"})
	gitIn(t, repo, "mv", "pkg/x/old.ts", "pkg/x/new.ts")
	commitFiles(t, repo, "three", map[string]string{"pkg/a.ts": "a3\n"})
	commitFiles(t, repo, "four", map[string]string{"top.ts": "t2\n"})
	gitIn(t, repo, "-c", "user.name=Ada", "-c", "user.email=a@example.com", "commit", "--allow-empty", "-m", "empty")

	churn, commits, err := GitChurn(repo, Since{Months: 6})
	if err != nil {
		t.Fatal(err)
	}
	want := Churn{"pkg/a.ts": 3, "pkg/x/old.ts": 1, "pkg/x/new.ts": 1, "top.ts": 2}
	if !reflect.DeepEqual(churn, want) || commits != 4 {
		t.Fatalf("whole repo: got %v over %d commits, want %v over 4", churn, commits, want)
	}

	churn, commits, err = GitChurn(filepath.Join(repo, "pkg"), Since{Months: 6})
	if err != nil {
		t.Fatal(err)
	}
	want = Churn{"a.ts": 3, "x/old.ts": 1, "x/new.ts": 1}
	if !reflect.DeepEqual(churn, want) || commits != 3 {
		t.Fatalf("subdirectory: got %v over %d commits, want %v over 3", churn, commits, want)
	}
}

func TestGitChurnKeysANonASCIINameAsWritten(t *testing.T) {
	repo := t.TempDir()
	initRepo(t, repo)
	name := "src/caf" + string(rune(0xe9)) + ".ts"
	commitFiles(t, repo, "one", map[string]string{name: "a\n"})
	commitFiles(t, repo, "two", map[string]string{name: "b\n"})

	churn, commits, err := GitChurn(repo, Since{Months: 6})
	if err != nil {
		t.Fatal(err)
	}
	want := Churn{name: 2}
	if !reflect.DeepEqual(churn, want) || commits != 2 {
		t.Fatalf("got %+q over %d commits, want %+q over 2", keys(churn), commits, keys(want))
	}
}

func TestGitChurnCountsARenameWithNoSharedPartUnderTheNewName(t *testing.T) {
	repo := t.TempDir()
	initRepo(t, repo)
	body := "one\ntwo\nthree\nfour\nfive\nsix\n"
	commitFiles(t, repo, "one", map[string]string{"lib/old.ts": body})
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "mv", "lib/old.ts", "src/new.ts")
	gitIn(t, repo, "-c", "user.name=Ada", "-c", "user.email=a@example.com", "commit", "-m", "two")

	churn, _, err := GitChurn(repo, Since{Months: 6})
	if err != nil {
		t.Fatal(err)
	}
	want := Churn{"lib/old.ts": 1, "src/new.ts": 1}
	if !reflect.DeepEqual(churn, want) {
		t.Fatalf("got %v, want %v", churn, want)
	}
}

// shallowClone clones src the way a CI checkout does, with only its latest
// depth commits.
func shallowClone(t *testing.T, src string, depth int) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "clone")
	abs, err := filepath.Abs(src)
	if err != nil {
		t.Fatal(err)
	}
	// a plain path makes git copy the repository and ignore --depth; a file url does not.
	url := "file:///" + strings.TrimPrefix(filepath.ToSlash(abs), "/")
	if out, err := exec.Command("git", "clone", "-q", fmt.Sprintf("--depth=%d", depth), url, dst).CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		filepath.WalkDir(filepath.Join(dst, ".git"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				os.Chmod(p, 0o666)
			}
			return nil
		})
	})
	return dst
}

// a shallow clone's oldest commit has no parent to diff against, so git lists
// every file it holds as added and each one reads as churned once.
func TestProjectCommitsSaysWhenAShallowCloneCutTheWindow(t *testing.T) {
	repo := t.TempDir()
	initRepo(t, repo)
	commitFiles(t, repo, "one", map[string]string{"a.ts": "a\n", "b.ts": "b\n", "c.ts": "c\n"})
	commitFiles(t, repo, "two", map[string]string{"a.ts": "a2\n"})
	commitFiles(t, repo, "three", map[string]string{"a.ts": "a3\n", "sub/d.ts": "d\n"})
	files := []string{filepath.Join(repo, "a.ts"), filepath.Join(repo, "b.ts"), filepath.Join(repo, "c.ts")}

	full, w := ProjectChurn(repo, files, Since{Months: 6})
	if want := (Churn{"a.ts": 3, "b.ts": 1, "c.ts": 1, "sub/d.ts": 1}); !reflect.DeepEqual(full, want) {
		t.Fatalf("full clone: got %v, want %v", full, want)
	}
	ranked := []Hotspot{{File: "a.ts", Churn: 3}}
	if note := w.Note(ranked); strings.Contains(note, "shallow") {
		t.Errorf("full clone: the note warns of a shallow clone: %q", note)
	}

	clone := shallowClone(t, repo, 1)
	cloned := []string{filepath.Join(clone, "a.ts"), filepath.Join(clone, "b.ts"), filepath.Join(clone, "c.ts")}
	churn, w := ProjectChurn(clone, cloned, Since{Months: 6})
	if want := (Churn{"a.ts": 1, "b.ts": 1, "c.ts": 1, "sub/d.ts": 1}); !reflect.DeepEqual(churn, want) {
		t.Fatalf("depth 1: got %v, want every file at 1, %v", churn, want)
	}
	ranked = []Hotspot{{File: "a.ts", Churn: 1}}
	if note := w.Note(ranked); !strings.Contains(note, "shallow clone") || !strings.Contains(note, "--unshallow") {
		t.Errorf("depth 1: the note does not say the clone is shallow: %q", note)
	}
	if _, w := ProjectChurn(filepath.Join(clone, "sub"), nil, Since{Months: 6}); !w.Shallow {
		t.Errorf("depth 1, read from a subdirectory: the window is not marked shallow")
	}

	// deep enough that the cut sits below the window's oldest commit: the counts are whole.
	clone = shallowClone(t, repo, 2)
	cloned = []string{filepath.Join(clone, "a.ts"), filepath.Join(clone, "b.ts"), filepath.Join(clone, "c.ts")}
	_, w = ProjectChurn(clone, cloned, Since{Commits: 1})
	if note := w.Note(ranked); strings.Contains(note, "shallow") {
		t.Errorf("depth 2, latest 1 commit: the note warns of a cut it never reached: %q", note)
	}
}

func keys(c Churn) []string {
	var out []string
	for k := range c {
		out = append(out, k)
	}
	return out
}

func TestWindowNote(t *testing.T) {
	churned := []Hotspot{{File: "a.ts", Churn: 2}, {File: "b.ts"}}
	flat := []Hotspot{{File: "a.ts"}, {File: "b.ts"}}
	for _, tc := range []struct {
		name   string
		w      Window
		ranked []Hotspot
		want   string
	}{
		{"no git", Window{Months: 6, Err: errors.New("not a repo")}, flat,
			"churn: no git history to read here - ranked by complexity alone"},
		{"empty", Window{Months: 6}, flat,
			"churn: 0 commits in the last 6 months - ranked by complexity alone; --months widens the window"},
		{"none to a ranked file", Window{Months: 1, Commits: 4}, flat,
			"churn: 4 commits in the last 1 month, none to a ranked file - ranked by complexity alone"},
		{"thin", Window{Months: 6, Commits: ThinWindow - 1}, churned,
			"churn: 19 commits in the last 6 months - under 20, so churn differences are mostly noise; --months widens the window"},
		{"enough", Window{Months: 6, Commits: ThinWindow}, churned,
			"churn: 20 commits in the last 6 months"},
		{"shallow", Window{Months: 6, Commits: 1, Shallow: true}, churned,
			"churn: 1 commit in the last 6 months - " + ShallowNote},
	} {
		if got := tc.w.Note(tc.ranked); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		if strings.ContainsAny(tc.w.Note(tc.ranked), "\n\t") {
			t.Errorf("%s: the note is not one line", tc.name)
		}
	}
}
