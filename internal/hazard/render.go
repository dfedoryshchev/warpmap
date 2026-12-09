package hazard

import (
	"fmt"
	"sort"
	"strings"
)

// MemoryDoc is where Claude Code documents when it reads AGENTS.md.
const MemoryDoc = `code.claude.com/docs/en/memory, "When Claude Code reads AGENTS.md"`

// Render writes the assessment as plain text for the terminal, or with md as
// the body of a markdown section.
func (a Assessment) Render(md bool) string {
	var b strings.Builder
	head := func(s string) {
		if md {
			fmt.Fprintf(&b, "%s\n\n", s)
		} else {
			fmt.Fprintf(&b, "%s\n", s)
		}
	}
	item := func(format string, args ...any) {
		lead := "  "
		if md {
			lead = "- "
		}
		fmt.Fprintf(&b, lead+format+"\n", args...)
	}
	end := func() {
		if md {
			b.WriteString("\n")
		}
	}

	head(fmt.Sprintf("The top %d hotspots with churn in the window, hottest first, beside the shipped files that depend on them, whether a test runs them (tested by: %s) and the agent commits that changed them. Not combined into a score.", Top, a.TestedBy))
	if len(a.Hazards) == 0 {
		item("none")
	}
	for _, h := range a.Hazards {
		item("#%-3d %.3f  churn=%-3d shipped=%-3d %-17s agent>=%-3d %s", h.Rank, h.Score, h.Churn, h.Shipped, h.Tested, h.AgentCommits, h.File)
	}
	end()

	head("guardrails, at the root:")
	for _, g := range a.Guardrails {
		found := "absent"
		if len(g.Found) > 0 {
			found = strings.Join(g.Found, ", ")
		}
		item("%s: %s", g.Name, found)
	}
	end()

	if len(a.Instructions) == 0 {
		head("instruction files: none")
	} else {
		head("instruction files:")
		for _, f := range a.Instructions {
			item("%s (%d bytes)", f.File, f.Bytes)
		}
		for _, s := range a.Shadowed {
			item("%s is not read by Claude Code by default: %s sits on its path with no @AGENTS.md line (%s)", s.File, s.By, MemoryDoc)
		}
	}
	end()

	f := a.Footprint
	head("agent footprint, a floor, not a share:")
	verb := "commits in the window name"
	if f.AtLeast == 1 {
		verb = "commit in the window names"
	}
	item("at least %d %s a known agent as author or in a %s trailer; at least %d of them changed a top hotspot", f.AtLeast, verb, TrailerKey, f.InHotspots)
	if len(f.ByAgent) > 0 {
		item("%s", f.agents())
	}
	if f.Window != "" {
		item("window: %s", f.Window)
	}
	item("a squash merge keeps a trailer only when its message carries it over, and an agent that commits under a person's name with no trailer is not counted")
	end()
	return b.String()
}

// agents names each agent counted, sorted, with its count: "Claude Code 3, Cursor 1".
func (f Footprint) agents() string {
	var names []string
	for n := range f.ByAgent {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = fmt.Sprintf("%s %d", n, f.ByAgent[n])
	}
	return strings.Join(parts, ", ")
}
