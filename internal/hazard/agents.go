package hazard

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Begin and End fence the block `warpmap agents` owns inside an instruction
// file; every byte outside them belongs to someone else and is never touched.
const (
	Begin = "<!-- warpmap:begin -->"
	End   = "<!-- warpmap:end -->"
)

// Block renders the top n hazards as the text an agent reads before it edits.
func (a Assessment) Block(n int) string {
	var b strings.Builder
	b.WriteString(Begin + "\n## Risk map\n\n")
	b.WriteString("Written by `warpmap agents` from the import graph and git history; a re-run replaces only this block.\n\n")
	hs := a.Hazards[:min(n, len(a.Hazards))]
	if len(hs) == 0 {
		b.WriteString("No file with churn in the window ranks as a hotspot, so nothing is flagged.\n")
		b.WriteString(End + "\n")
		return b.String()
	}
	b.WriteString("These files change often, are complex and have other files depending on them. Be careful here, run the tests, keep the change local.\n\n")
	untested := false
	for _, h := range hs {
		if h.Tested == "not in the graph" {
			fmt.Fprintf(&b, "- `%s`: %d %s in the window, outside the import graph so dependents and tests are not known\n",
				h.File, h.Churn, plural(h.Churn, "change", "changes"))
			continue
		}
		fmt.Fprintf(&b, "- `%s`: %d %s in the window, %d shipped %s, %s\n",
			h.File, h.Churn, plural(h.Churn, "change", "changes"), h.Shipped, plural(h.Shipped, "dependent", "dependents"), testNote(h.Tested))
		untested = untested || h.Tested == "untested"
	}
	if untested {
		b.WriteString("\nWhere no test runs a file, add one before you change it.\n")
	}
	b.WriteString(End + "\n")
	return b.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func testNote(tested string) string {
	switch tested {
	case "tested":
		return "a test runs it"
	case "untested":
		return "no test runs it"
	case "types only":
		return "tests import it only for types"
	}
	return "not in the import graph"
}

// Splice puts block into existing: in place of a marked block when there is
// one, else after everything already there. It fails when a marker is left
// half there, since guessing which lines were ours could eat someone else's.
func Splice(existing, block string) (string, error) {
	i, j := strings.Index(existing, Begin), strings.Index(existing, End)
	switch {
	case i < 0 && j < 0:
		if existing == "" {
			return block, nil
		}
		if !strings.HasSuffix(existing, "\n") {
			existing += "\n"
		}
		return existing + "\n" + block, nil
	case i < 0 || j < i:
		return "", fmt.Errorf("the %q and %q markers do not pair up", Begin, End)
	}
	end := j + len(End)
	if strings.HasPrefix(existing[end:], "\r\n") {
		end += 2
	} else if strings.HasPrefix(existing[end:], "\n") {
		end++
	}
	return existing[:i] + block + existing[end:], nil
}

// ShadowedAbove names the CLAUDE.md, .claude/CLAUDE.md or CLAUDE.local.md that
// makes Claude Code skip an AGENTS.md written into dir: one in dir or any
// directory above it. A CLAUDE.md in dir that imports AGENTS.md clears it.
func ShadowedAbove(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	for _, f := range []string{"CLAUDE.md", ".claude/CLAUDE.md"} {
		if b, err := os.ReadFile(filepath.Join(abs, filepath.FromSlash(f))); err == nil && imports(b, f) {
			return ""
		}
	}
	for d := abs; ; {
		for _, f := range []string{"CLAUDE.md", ".claude/CLAUDE.md", "CLAUDE.local.md"} {
			p := filepath.Join(d, filepath.FromSlash(f))
			if _, err := os.Stat(p); err == nil {
				return filepath.ToSlash(p)
			}
		}
		up := filepath.Dir(d)
		if up == d {
			return ""
		}
		d = up
	}
}
