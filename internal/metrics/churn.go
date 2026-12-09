package metrics

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/gitcmd"
)

// Churn counts how many commits touched each file within the window, keyed by
// the path relative to the directory git was asked about, with forward slashes.
type Churn map[string]int

// ThinWindow is the fewest commits a churn window needs before its counts are
// worth ranking on. Below it, one commit more or less reorders the table.
const ThinWindow = 20

// ShallowNote is what a churn count read from a shallow clone is worth.
const ShallowNote = "from a shallow clone, whose oldest commit counts every file as changed, so churn is not the history; git fetch --unshallow reads all of it"

// Window is what reading the history found: how far back it looked, how many
// commits touched the project in that time, and why it could not read any.
type Window struct {
	Months  int
	Commits int
	// Latest is the commit count the window was capped at, 0 for a window of months.
	Latest int
	// Oldest is the date of the earliest commit a Latest window holds.
	Oldest string
	// Shallow is set when the window reaches the cut of a shallow clone, whose
	// oldest commit lists every file it holds as changed.
	Shallow bool
	Err     error
}

// Since says how far back churn reads: the last Months of history, or when
// Commits is set the latest Commits commits whatever their age.
type Since struct {
	Months  int
	Commits int
}

// Note is the line that says what the churn column rests on. ranked is the
// ranking built from it, so the note can say when it fell back to complexity.
func (w Window) Note(ranked []Hotspot) string {
	if w.Err != nil {
		return "churn: no git history to read here - ranked by complexity alone"
	}
	window := "churn: " + w.Span()
	if w.Shallow {
		return window + " - " + ShallowNote
	}
	churned := false
	for _, h := range ranked {
		if h.Churn > 0 {
			churned = true
			break
		}
	}
	switch {
	case !churned && w.Commits > 0:
		return window + ", none to a ranked file - ranked by complexity alone"
	case !churned:
		return window + " - ranked by complexity alone; " + w.widener() + " widens the window"
	case w.Commits < ThinWindow:
		return fmt.Sprintf("%s - under %d, so churn differences are mostly noise; %s widens the window", window, ThinWindow, w.widener())
	}
	return window
}

func (w Window) widener() string {
	if w.Latest > 0 {
		return "--commits"
	}
	return "--months"
}

// Span is how much history the window holds: "12 commits in the last 6 months",
// or "latest 74 commits, since 2026-05-01" for a window capped by count.
func (w Window) Span() string {
	if w.Latest > 0 {
		s := "latest " + plural(w.Commits, "commit")
		if w.Oldest != "" {
			s += ", since " + w.Oldest
		}
		return s
	}
	return fmt.Sprintf("%s in the last %s", plural(w.Commits, "commit"), plural(w.Months, "month"))
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// Commit is one commit in the window: its hash, its author after the repo's
// .mailmap, the people its message names in a CoauthorTrailer, and the files it
// changed, keyed as Churn keys them.
type Commit struct {
	Hash      string
	Name      string
	Email     string
	Date      string
	Coauthors []string
	Files     []string
}

// CoauthorTrailer is the git trailer a commit names a second author in.
const CoauthorTrailer = "Co-authored-by"

// GitCommits reads the window since covers under dir, one Commit per commit that
// changed something there. dir may sit below the repo root: only its own changes
// count, keyed relative to it. A commit count is applied after the pathspec, so
// it counts commits that touched dir, not commits in the repo.
func GitCommits(dir string, since Since) ([]Commit, error) {
	window := "--since=" + fmt.Sprintf("%d months ago", since.Months)
	if since.Commits > 0 {
		window = fmt.Sprintf("--max-count=%d", since.Commits)
	}
	out, err := gitcmd.Command(dir, "log", window, "--no-merges", "--no-ext-diff", "--no-textconv",
		"--relative", "-z", "--numstat", "--date=short", "--format="+logFormat, "--", ".").Output()
	if err != nil {
		return nil, err
	}
	return parseLog(string(out)), nil
}

const logFormat = "%x00%H%x00%aN%x00%aE%x00%ad%x00%(trailers:key=" + CoauthorTrailer + ",valueonly,separator=%x1f)"

// parseLog reads `git log -z --numstat --date=short --format=<logFormat>`.
// Every field ends in NUL, so an empty field starts a commit, the next five are
// its header, and each file is `added<TAB>deleted<TAB>path`, or for a rename an empty
// path followed by the old and the new name as fields of their own.
func parseLog(out string) []Commit {
	fields := strings.Split(out, "\x00")
	var commits []Commit
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if f == "" {
			if i+5 >= len(fields) {
				break
			}
			c := Commit{Hash: strings.TrimSpace(fields[i+1]), Name: fields[i+2], Email: fields[i+3], Date: fields[i+4]}
			for _, v := range strings.Split(fields[i+5], "\x1f") {
				if v = strings.TrimSpace(v); v != "" {
					c.Coauthors = append(c.Coauthors, v)
				}
			}
			commits = append(commits, c)
			i += 5
			if i+1 < len(fields) {
				// git ends the header with a newline before the first file, inside that file's field.
				fields[i+1] = strings.TrimPrefix(fields[i+1], "\n")
				if fields[i+1] == "" {
					i++
				}
			}
			continue
		}
		parts := strings.SplitN(f, "\t", 3)
		if len(parts) != 3 || len(commits) == 0 {
			continue
		}
		path := parts[2]
		if path == "" {
			if i+2 >= len(fields) {
				break
			}
			path = fields[i+2]
			i += 2
		}
		c := &commits[len(commits)-1]
		c.Files = append(c.Files, path)
	}
	return commits
}

// ChurnOf counts the changes each file got across commits.
func ChurnOf(commits []Commit) Churn {
	churn := Churn{}
	for _, c := range commits {
		for _, f := range c.Files {
			churn[f]++
		}
	}
	return churn
}

// GitChurn walks the window since covers under dir and counts changes
// per file, and the commits that made them. dir may sit below the repo root:
// only its own changes count, keyed relative to it.
func GitChurn(dir string, since Since) (Churn, int, error) {
	commits, err := GitCommits(dir, since)
	if err != nil {
		return nil, 0, err
	}
	return ChurnOf(commits), len(commits), nil
}

// ProjectChurn is GitChurn for a project whose files may sit in more than one
// repo; ProjectCommits says how each repo is read.
func ProjectChurn(dir string, files []string, since Since) (Churn, Window) {
	commits, w := ProjectCommits(dir, files, since)
	return ChurnOf(commits), w
}

// ProjectCommits is GitCommits for a project whose files may sit in more than
// one repo: a folder of clones, or a repo holding nested repos or submodules.
// The repo at dir is read as GitCommits reads it; every other repo that holds
// one of files is asked about its own history, and its paths are keyed relative
// to dir, where the lookups expect them. The window's error is GitCommits' for
// dir, and only when no other repo answered either. A commit count caps each repo
// on its own.
func ProjectCommits(dir string, files []string, since Since) ([]Commit, Window) {
	w := Window{Months: since.Months, Latest: since.Commits}
	commits, err := GitCommits(dir, since)
	answered := err == nil
	w.Shallow = answered && reachesCut(dir, commits)
	for _, root := range nestedRepos(dir, files) {
		nested, cerr := GitCommits(root, since)
		if cerr != nil {
			continue
		}
		answered = true
		w.Shallow = w.Shallow || reachesCut(root, nested)
		prefix, rerr := filepath.Rel(dir, root)
		if rerr != nil {
			w.Commits += len(nested)
			continue
		}
		prefix = filepath.ToSlash(prefix) + "/"
		for _, c := range nested {
			for i, f := range c.Files {
				c.Files[i] = prefix + f
			}
			commits = append(commits, c)
		}
	}
	w.Commits += len(commits)
	for _, c := range commits {
		if c.Date != "" && (w.Oldest == "" || c.Date < w.Oldest) {
			w.Oldest = c.Date
		}
	}
	if !answered {
		w.Err = err
	}
	return commits, w
}

// reachesCut says whether commits hold a commit a shallow clone of the repo at
// dir was cut at. A clone deep enough that the cut sits below the window reads
// whole counts and is not flagged.
func reachesCut(dir string, commits []Commit) bool {
	if len(commits) == 0 {
		return false
	}
	out, err := gitcmd.Command(dir, "rev-parse", "--is-shallow-repository", "--git-path", "shallow").Output()
	if err != nil {
		return false
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 || strings.TrimSpace(lines[0]) != "true" {
		return false
	}
	path := filepath.FromSlash(strings.TrimSpace(lines[1]))
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	cut := map[string]bool{}
	for _, line := range strings.Fields(string(b)) {
		cut[line] = true
	}
	for _, c := range commits {
		if cut[c.Hash] {
			return true
		}
	}
	return false
}

// nestedRepos finds the root of every repo below dir that holds one of files,
// by looking for the nearest .git above each file's directory.
func nestedRepos(dir string, files []string) []string {
	top := filepath.Clean(dir)
	rootOf := map[string]string{}
	var find func(d string) string
	find = func(d string) string {
		if r, ok := rootOf[d]; ok {
			return r
		}
		r := ""
		if d != top {
			if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
				r = d
			} else if parent := filepath.Dir(d); parent != d {
				r = find(parent)
			}
		}
		rootOf[d] = r
		return r
	}
	seen := map[string]bool{}
	var roots []string
	for _, f := range files {
		if r := find(filepath.Dir(f)); r != "" && !seen[r] {
			seen[r] = true
			roots = append(roots, r)
		}
	}
	sort.Strings(roots)
	return roots
}
