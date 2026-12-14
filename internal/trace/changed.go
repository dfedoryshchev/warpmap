package trace

import (
	"bytes"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/config"
	"github.com/dfedoryshchev/warpmap/internal/gitcmd"
	"github.com/dfedoryshchev/warpmap/internal/graph"
)

// TestsFor is the one answer to "which tests can this change break", for the
// command line and the MCP tool alike. changed holds paths as a user wrote
// them: blank ones and repeats are dropped, and one matching ignore does not
// count; excused is how many that was.
func TestsFor(dir string, g graph.Graph, changed, ignore []string) (s Selection, excused int) {
	excuse := config.Config{Ignore: ignore}
	seen := map[string]bool{}
	var kept []string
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
	return SelectTests(dir, g, kept), excused
}

// GitChanged lists the files changed under dir, relative to it with forward
// slashes: those on the branch since it left base, and with uncommitted the
// ones changed since the last commit, untracked files included.
func GitChanged(dir, base string, uncommitted bool) ([]string, error) {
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
