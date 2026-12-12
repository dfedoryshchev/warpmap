package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/config"
	"github.com/dfedoryshchev/warpmap/internal/gitcmd"
	"github.com/dfedoryshchev/warpmap/internal/graph"
	"github.com/dfedoryshchev/warpmap/internal/trace"
)

// fullSuiteExit is what `tests` exits with when the change holds a file the graph
// cannot place, so a script can tell "run everything" from an empty selection.
const fullSuiteExit = 3

func testsCmd(args []string) int {
	fset := flag.NewFlagSet("tests", flag.ExitOnError)
	base := fset.String("base", "", "read the changed files from git diff <ref>...HEAD")
	uncommitted := fset.Bool("uncommitted", false, "add the files changed since the last commit, untracked ones included")
	why := fset.Bool("why", false, "name the changed files each test reaches")
	var ignore pathList
	fset.Var(&ignore, "ignore", "a changed file matching this pattern does not count; repeat for more")
	rest := parseArgs(fset, args)
	dir := arg(rest, 0)
	var files []string
	if len(rest) > 1 {
		files = rest[1:]
	}
	fromGit := *base != "" || *uncommitted
	if dir == "" || (len(files) == 0) == !fromGit {
		fmt.Fprintln(os.Stderr, "usage: warpmap tests <dir> <file>... | - | --base <ref> [--uncommitted]")
		return 2
	}
	var changed []string
	if fromGit {
		c, err := gitChanged(dir, *base, *uncommitted)
		if err != nil {
			fmt.Fprintf(os.Stderr, "tests: %v\n", err)
			return 2
		}
		changed = c
	} else {
		for _, f := range files {
			if f != "-" {
				changed = append(changed, f)
				continue
			}
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() {
				changed = append(changed, sc.Text())
			}
			if err := sc.Err(); err != nil {
				fmt.Fprintf(os.Stderr, "tests: reading stdin: %v\n", err)
				return 2
			}
		}
	}
	excuse := config.Config{Ignore: ignore}
	seen := map[string]bool{}
	var kept []string
	excused := 0
	for _, c := range changed {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		c = path.Clean(filepath.ToSlash(c))
		if seen[c] {
			continue
		}
		seen[c] = true
		if excuse.Ignored(c) {
			excused++
			continue
		}
		kept = append(kept, c)
	}
	s := trace.SelectTests(dir, graph.Build(sourceFiles(dir)), kept)
	if excused > 0 {
		fmt.Fprintf(os.Stderr, "%d changed %s excused by --ignore\n", excused, plural(excused, "file", "files"))
	}
	if len(s.Full) > 0 {
		for _, f := range s.Full {
			fmt.Fprintf(os.Stderr, "run the full suite: %s %s\n", f.File, f.Why)
		}
		return fullSuiteExit
	}
	for _, f := range s.DeletedTests {
		fmt.Fprintf(os.Stderr, "%s was deleted, nothing of it to run\n", f)
	}
	for _, t := range s.Tests {
		if *why {
			fmt.Printf("%s  via %s\n", t, strings.Join(s.Via[t], ", "))
		} else {
			fmt.Println(t)
		}
	}
	fmt.Fprintf(os.Stderr, "%d of %d test files selected\n", len(s.Tests), s.Total)
	return 0
}

// gitChanged lists the files changed under dir, relative to it with forward
// slashes: those on the branch since it left base, and with uncommitted the
// ones changed since the last commit, untracked files included.
func gitChanged(dir, base string, uncommitted bool) ([]string, error) {
	var out []string
	run := func(args ...string) error {
		cmd := gitcmd.Command(dir, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		b, err := cmd.Output()
		if err != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = err.Error()
			}
			return fmt.Errorf("git %s: %s", args[0], msg)
		}
		for _, p := range strings.Split(string(b), "\x00") {
			if p != "" {
				out = append(out, p)
			}
		}
		return nil
	}
	if base != "" {
		if strings.HasPrefix(base, "-") {
			return nil, fmt.Errorf("--base %s reads as an option, not a ref", base)
		}
		if err := run("diff", "--name-only", "--relative", "--no-renames", "-z", base+"...HEAD", "--"); err != nil {
			return nil, err
		}
	}
	if uncommitted {
		// diff-index compares the index's stat data and never hashes a file through
		// a clean filter the repository's config names; a file touched but not
		// changed is listed, which only widens the selection.
		if err := run("diff-index", "--name-only", "--relative", "--no-renames", "-z", "HEAD", "--"); err != nil {
			return nil, err
		}
		if err := run("ls-files", "--others", "--exclude-standard", "-z"); err != nil {
			return nil, err
		}
	}
	return out, nil
}
