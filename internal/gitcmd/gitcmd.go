// Package gitcmd runs git in a repository warpmap was pointed at.
package gitcmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Command is `git -C dir args...`. The repository's .git/config travels with
// a checkout someone else handed over, and two of its settings name a program
// git starts on a plain read: core.fsmonitor on every index read, gpg.program
// for each signed commit log prints under log.showSignature. Both are switched
// off on the command line, which outranks the repository's own config, and a
// partial clone is kept from fetching the objects it lacks.
//
// The rest of the git metadata travels too, and git follows the paths it names
// without asking: the gitdir a .git file points at, commondir and the object
// alternates. On Windows a network path there makes git open it, and opening
// it makes Windows sign in to that host as the user. When any of them names a
// network path, or an absolute path outside the repository, git is not
// started: the returned command fails on Run, Output and Start as git missing
// would, and stderr says why once per repository.
func Command(dir string, args ...string) *exec.Cmd {
	full := append([]string{
		"--no-optional-locks", "-C", dir,
		"-c", "core.fsmonitor=false",
		"-c", "log.showSignature=false",
	}, args...)
	cmd := exec.Command("git", full...)
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1")
	if top, why := offMachine(dir); why != "" {
		cmd.Err = errors.New("git not run: " + why)
		if _, seen := warned.LoadOrStore(top, true); !seen {
			fmt.Fprintf(os.Stderr, "git: not run for %s: %s - read as a folder with no git\n", top, why)
		}
	}
	return cmd
}

var warned sync.Map

// offMachine climbs from dir the way git looks for its repository and checks
// every .git on the way, since git passes over one that is not a repository
// and keeps climbing. why is empty when git may run. No path is opened before
// it has been checked: opening a network path is what leaks.
func offMachine(dir string) (top, why string) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir, ""
	}
	for d := abs; ; {
		if why := checkRepo(d); why != "" {
			return d, why
		}
		parent := filepath.Dir(d)
		if parent == d {
			return abs, ""
		}
		d = parent
	}
}

func checkRepo(top string) string {
	dotGit := filepath.Join(top, ".git")
	fi, err := os.Lstat(dotGit)
	if err != nil {
		return ""
	}
	gitDir := dotGit
	switch {
	case fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
		target, err := os.Readlink(dotGit)
		if err != nil {
			return ".git is a link that cannot be read"
		}
		if gitDir, err = resolve(target, top, top); err != nil {
			return ".git links to " + err.Error()
		}
	case !fi.IsDir():
		b, err := os.ReadFile(dotGit)
		if err != nil {
			return ""
		}
		line, _, _ := strings.Cut(string(b), "\n")
		value, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "gitdir:")
		if !ok {
			return ""
		}
		if gitDir, err = resolve(strings.TrimSpace(value), top, top); err != nil {
			return "the .git file names " + err.Error()
		}
	}
	objectDirs := []string{filepath.Join(gitDir, "objects")}
	if value, ok := readLine(filepath.Join(gitDir, "commondir")); ok {
		common, err := resolve(value, gitDir, top)
		if err != nil {
			return "commondir names " + err.Error()
		}
		objectDirs = append(objectDirs, filepath.Join(common, "objects"))
	}
	return checkAlternates(objectDirs, top)
}

// checkAlternates follows each object directory's info/alternates as deep as
// git does, five levels.
func checkAlternates(objectDirs []string, top string) string {
	for depth := 0; depth <= 5 && len(objectDirs) > 0; depth++ {
		var next []string
		for _, objects := range objectDirs {
			b, err := os.ReadFile(filepath.Join(objects, "info", "alternates"))
			if err != nil {
				continue
			}
			for _, line := range strings.Split(string(b), "\n") {
				line = strings.TrimRight(line, "\r")
				if line == "" || line[0] == '#' {
					continue
				}
				if line[0] == '"' {
					if u, err := strconv.Unquote(line); err == nil {
						line = u
					}
				}
				alt, err := resolve(line, objects, top)
				if err != nil {
					return "objects/info/alternates names " + err.Error()
				}
				next = append(next, alt)
			}
		}
		objectDirs = next
	}
	return ""
}

func readLine(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	line, _, _ := strings.Cut(string(b), "\n")
	line = strings.TrimSpace(line)
	return line, line != ""
}

// resolve turns a path from git metadata into the one git would open, or says
// why it must not be opened. A relative path stays on the disk it is read
// from; an absolute one has to sit inside the repository.
func resolve(value, base, top string) (string, error) {
	isSep := func(c byte) bool { return c == '/' || c == '\\' }
	if len(value) >= 2 && isSep(value[0]) && isSep(value[1]) {
		return "", fmt.Errorf("a network path, %s", value)
	}
	if !filepath.IsAbs(value) {
		if filepath.VolumeName(value) != "" || (len(value) > 0 && isSep(value[0])) {
			return "", fmt.Errorf("a path outside the repository, %s", value)
		}
		return filepath.Join(base, value), nil
	}
	p := filepath.Clean(value)
	rel, err := filepath.Rel(top, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("a path outside the repository, %s", value)
	}
	return p, nil
}
