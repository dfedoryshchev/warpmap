package trace

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/coverage"
	"github.com/dfedoryshchev/warpmap/internal/graph"
)

// Selection is the test files a change can break.
type Selection struct {
	// Tests are project-relative with forward slashes, in path order.
	Tests []string
	// Via names, per selected test, the changed files that put it in, in path order.
	Via map[string][]string
	// Total counts the test files in the graph.
	Total int
	// Full holds the changed files that leave the graph unable to answer: while it
	// is not empty, the selection is not to be trusted and the whole suite runs.
	Full []Forced
	// DeletedTests are changed test files no longer on disk; nothing is left of
	// them to run.
	DeletedTests []string
}

// Forced is a changed file that forces the full suite, and why.
type Forced struct {
	File string
	Why  string
}

// runnable is a test file a runner is handed. conftest.py is configuration that
// pytest loads by directory, not a test to name on its command line.
func runnable(rel string) bool {
	return coverage.IsTest(rel) && !strings.EqualFold(path.Base(rel), "conftest.py")
}

// SelectTests picks the tests a change can break: a changed test, and every
// test that reaches a changed file through imports at any depth, type-only
// imports included. changed holds paths relative to dir with forward slashes.
// A changed conftest.py selects every test under its directory. A deleted
// source file, a `<tool>.config.<ext>`, or a changed file the graph does not
// hold (a manifest, a config, a fixture), lands in Full.
func SelectTests(dir string, g graph.Graph, changed []string) Selection {
	byRel := map[string]string{}
	var tests []string
	for _, f := range g.Files {
		r := relSlash(dir, f)
		byRel[r] = f
		if runnable(r) {
			tests = append(tests, r)
		}
	}
	via := map[string]map[string]bool{}
	add := func(test, from string) {
		if via[test] == nil {
			via[test] = map[string]bool{}
		}
		via[test][from] = true
	}
	s := Selection{Total: len(tests)}
	for _, c := range changed {
		walked, inGraph := byRel[c]
		switch {
		case strings.EqualFold(path.Base(c), "conftest.py"):
			under := path.Dir(c) + "/"
			for _, t := range tests {
				if under == "./" || strings.HasPrefix(t, under) {
					add(t, c)
				}
			}
		case inGraph && graph.IsToolConfig(strings.ToLower(path.Base(c))):
			s.Full = append(s.Full, Forced{c, "changed, and a tool loads it by name, so no import says which tests it reaches"})
		case inGraph:
			if runnable(c) {
				add(c, c)
			}
			for _, f := range BlastRadius(g, walked, 0) {
				if r := relSlash(dir, f); runnable(r) {
					add(r, c)
				}
			}
		case !onDisk(filepath.Join(dir, filepath.FromSlash(c))):
			if coverage.IsTest(c) {
				s.DeletedTests = append(s.DeletedTests, c)
			} else {
				s.Full = append(s.Full, Forced{c, "was deleted, and the graph no longer holds what imported it"})
			}
		default:
			s.Full = append(s.Full, Forced{c, "changed, and the import graph cannot say which tests read it"})
		}
	}
	s.Via = map[string][]string{}
	for t, from := range via {
		s.Tests = append(s.Tests, t)
		for f := range from {
			s.Via[t] = append(s.Via[t], f)
		}
		sort.Strings(s.Via[t])
	}
	sort.Strings(s.Tests)
	return s
}

func onDisk(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func relSlash(dir, f string) string {
	r, err := filepath.Rel(dir, f)
	if err != nil {
		return filepath.ToSlash(f)
	}
	return filepath.ToSlash(r)
}
