package gitcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCommandRefusesGitMetadataThatLeavesTheMachine(t *testing.T) {
	cases := map[string]map[string]string{
		// an in-tree alternate is fine, but git follows its own alternates too.
		"chained alternate": {
			".git/HEAD":                     "ref: refs/heads/main\n",
			".git/objects/info/alternates":  "../../store/objects\n",
			"store/objects/info/alternates": `\\127.0.0.1\none\objects` + "\n",
			"src/a.ts":                      "",
		},
		"alternate under commondir": {
			".git/HEAD":                      "ref: refs/heads/main\n",
			".git/commondir":                 "../common\n",
			"common/objects/info/alternates": "//127.0.0.1/none/objects\n",
		},
		"quoted alternate": {
			".git/HEAD":                    "ref: refs/heads/main\n",
			".git/objects/info/alternates": `"//127.0.0.1/none/objects"` + "\n",
		},
		// git passes over a .git that is not a repository and keeps climbing.
		"parent past an empty .git": {
			".git":           "gitdir: //127.0.0.1/none/x\n",
			"pkg/.git/.keep": "",
		},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			dir := tree(t, files)
			if name == "parent past an empty .git" {
				dir = filepath.Join(dir, "pkg")
			}
			cmd := Command(dir, "status")
			if cmd.Err == nil || !strings.Contains(cmd.Err.Error(), "network path") {
				t.Fatalf("Err = %v, want a refusal naming a network path", cmd.Err)
			}
		})
	}
}

func TestCommandAcceptsLocalGitMetadata(t *testing.T) {
	cases := map[string]map[string]string{
		"no git at all": {"src/a.ts": ""},
		"in-tree absolute alternate": {
			".git/HEAD": "ref: refs/heads/main\n",
		},
		"relative gitdir": {
			".git/modules/sub/HEAD": "ref: refs/heads/main\n",
			"sub/.git":              "gitdir: ../.git/modules/sub\n",
		},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			dir := tree(t, files)
			if name == "in-tree absolute alternate" {
				alt := filepath.Join(dir, "store", "objects")
				if err := os.MkdirAll(filepath.Join(dir, ".git", "objects", "info"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, ".git", "objects", "info", "alternates"), []byte(alt+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if name == "relative gitdir" {
				dir = filepath.Join(dir, "sub")
			}
			if cmd := Command(dir, "status"); cmd.Err != nil {
				t.Fatalf("Err = %v, want none", cmd.Err)
			}
		})
	}
}
