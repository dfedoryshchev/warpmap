// Package mcp exposes warpmap's audit as an MCP server over stdio, so an agent can
// query the risk map (hotspots, blast radius, test gaps) before it touches code.
package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/config"
	"github.com/dfedoryshchev/warpmap/internal/covreport"
	"github.com/dfedoryshchev/warpmap/internal/graph"
	"github.com/dfedoryshchev/warpmap/internal/metrics"
	"github.com/dfedoryshchev/warpmap/internal/risk"
	"github.com/dfedoryshchev/warpmap/internal/trace"
)

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// tested reads the coverage report as the command line does, its note on
// stderr, where the hotspots tool writes its own.
func tested(dir string, files []string) map[string]bool {
	ran, _, note := covreport.Tested(dir, files)
	fmt.Fprintln(os.Stderr, note)
	return ran
}

func reply(id json.RawMessage, result any) {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	fmt.Println(string(b))
}

func toolSpecs() []map[string]any {
	dirArg := map[string]any{
		"type":       "object",
		"properties": map[string]any{"dir": map[string]any{"type": "string"}},
		"required":   []string{"dir"},
	}
	traceArg := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"dir":  map[string]any{"type": "string"},
			"file": map[string]any{"type": "string"},
		},
		"required": []string{"dir", "file"},
	}
	riskArg := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"dir":   map[string]any{"type": "string"},
			"files": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
		"required": []string{"dir", "files"},
	}
	paths := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	testsArg := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"dir":         map[string]any{"type": "string"},
			"files":       paths,
			"base":        map[string]any{"type": "string"},
			"uncommitted": map[string]any{"type": "boolean"},
			"ignore":      paths,
		},
		"required": []string{"dir"},
	}
	return []map[string]any{
		{"name": "hotspots", "description": "rank the riskiest files (churn x complexity)", "inputSchema": dirArg},
		{"name": "trace", "description": "blast radius: files that depend on a given file", "inputSchema": traceArg},
		{"name": "risk", "description": "blast radius + test gaps for the files a change touches, with a verdict", "inputSchema": riskArg},
		{"name": "testgap", "description": "untested files ranked by blast radius", "inputSchema": dirArg},
		{"name": "tests", "description": "the test files a change can break: tests (run only these), or fullSuite true with the reason", "inputSchema": testsArg},
	}
}

// Serve runs a minimal MCP server (newline-delimited JSON-RPC over stdio). version is
// reported in the initialize handshake; sources returns the source files under a
// directory (injected so this package stays small).
func Serve(version string, sources func(string) []string) {
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var req request
		if json.Unmarshal(line, &req) != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			reply(req.ID, map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "warpmap", "version": version},
			})
		case "tools/list":
			reply(req.ID, map[string]any{"tools": toolSpecs()})
		case "tools/call":
			handleCall(req, sources)
		}
	}
}

func projectPath(dir, f string) string {
	r, err := filepath.Rel(dir, f)
	if err != nil {
		return filepath.ToSlash(f)
	}
	return filepath.ToSlash(r)
}

func pathLines(dir string, files []string) string {
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, projectPath(dir, f))
	}
	sort.Strings(paths)
	return strings.Join(append(paths, ""), "\n")
}

func replyMissing(id json.RawMessage, missing []string) {
	text := strings.Join(missing, ", ") + " is not in the graph"
	reply(id, map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": true,
	})
}

func replyError(id json.RawMessage, text string) {
	reply(id, map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": true,
	})
}

// replyTests answers the tests tool with the selection `warpmap tests` prints.
// Run the full suite is an answer, not an error: fullSuite is set, reason names
// the files that forced it, and tests is empty.
func replyTests(id json.RawMessage, dir string, files []string, base string, uncommitted bool, ignore []string, sources func(string) []string) {
	fromGit := base != "" || uncommitted
	if (len(files) == 0) == !fromGit {
		replyError(id, "tests needs either files or a base ref (base, uncommitted), not both and not neither")
		return
	}
	changed := files
	if fromGit {
		c, err := trace.GitChanged(dir, base, uncommitted)
		if err != nil {
			replyError(id, fmt.Sprintf("tests: %v", err))
			return
		}
		changed = c
	}
	s, _ := trace.TestsFor(dir, graph.Build(sources(dir)), changed, ignore)

	type forced struct {
		File string `json:"file"`
		Why  string `json:"why"`
	}
	out := map[string]any{
		"tests":        []string{},
		"via":          map[string][]string{},
		"total":        s.Total,
		"fullSuite":    len(s.Full) > 0,
		"reason":       "",
		"forced":       []forced{},
		"deletedTests": []string{},
	}
	var text strings.Builder
	if len(s.Full) > 0 {
		var reasons []string
		var fs []forced
		for _, f := range s.Full {
			reasons = append(reasons, f.File+" "+f.Why)
			fs = append(fs, forced{f.File, f.Why})
			fmt.Fprintf(&text, "run the full suite: %s %s\n", f.File, f.Why)
		}
		out["reason"] = strings.Join(reasons, "; ")
		out["forced"] = fs
	} else {
		if len(s.Tests) > 0 {
			out["tests"] = s.Tests
			out["via"] = s.Via
		}
		for _, t := range s.Tests {
			text.WriteString(t + "\n")
		}
		if len(s.Tests) == 0 {
			text.WriteString("no test file reaches the change\n")
		}
		if len(s.DeletedTests) > 0 {
			out["deletedTests"] = s.DeletedTests
		}
	}
	reply(id, map[string]any{
		"content":           []map[string]any{{"type": "text", "text": text.String()}},
		"structuredContent": out,
	})
}

func handleCall(req request, sources func(string) []string) {
	var p struct {
		Name string `json:"name"`
		Args struct {
			Dir         string   `json:"dir"`
			File        string   `json:"file"`
			Files       []string `json:"files"`
			Base        string   `json:"base"`
			Uncommitted bool     `json:"uncommitted"`
			Ignore      []string `json:"ignore"`
		} `json:"arguments"`
	}
	json.Unmarshal(req.Params, &p)

	// sources walks under the project's warpmap.json and the command line stops
	// the process on a malformed one, which here would end the whole session, so
	// the file is checked first and its error answered as this call's result.
	cfg, err := config.Load(p.Args.Dir)
	if err != nil {
		reply(req.ID, map[string]any{
			"content": []map[string]any{{"type": "text", "text": fmt.Sprintf("%s: %v", config.FileName, err)}},
			"isError": true,
		})
		return
	}

	var text string
	switch p.Name {
	case "hotspots":
		files := sources(p.Args.Dir)
		churn, window := metrics.ProjectChurn(p.Args.Dir, files, metrics.Since{Months: 6})
		ranked := metrics.Hotspots(p.Args.Dir, files, churn)
		fmt.Fprintln(os.Stderr, window.Note(ranked))
		for i, h := range ranked {
			if i >= 10 {
				break
			}
			text += fmt.Sprintf("%s  %.3f\n", projectPath(p.Args.Dir, h.File), h.Score)
		}
	case "trace":
		g := graph.Build(sources(p.Args.Dir))
		if missing := g.Missing(p.Args.Dir, []string{p.Args.File}); len(missing) > 0 {
			replyMissing(req.ID, missing)
			return
		}
		br := trace.BlastRadius(g, filepath.Join(p.Args.Dir, p.Args.File), 0)
		shipped, tests := trace.Split(p.Args.Dir, br)
		text = fmt.Sprintf("%d files depend on %s (%s)\n", len(br), p.Args.File, trace.Counts(len(shipped), len(tests)))
		text += pathLines(p.Args.Dir, shipped)
		if len(tests) > 0 {
			text += "tests:\n" + pathLines(p.Args.Dir, tests)
		}
	case "testgap":
		listed := 0
		files := sources(p.Args.Dir)
		for _, gap := range risk.TestGaps(p.Args.Dir, graph.Build(files), tested(p.Args.Dir, files)) {
			if listed >= 10 {
				break
			}
			if gap.TypesOnly {
				continue
			}
			text += fmt.Sprintf("%s  %d\n", projectPath(p.Args.Dir, gap.File), gap.Blast)
			listed++
		}
	case "risk":
		if len(p.Args.Files) == 0 {
			text = "risk needs at least one file in files"
			break
		}
		files := sources(p.Args.Dir)
		g := graph.Build(files)
		if missing := g.Missing(p.Args.Dir, p.Args.Files); len(missing) > 0 {
			replyMissing(req.ID, missing)
			return
		}
		var b strings.Builder
		risk.Assess(p.Args.Dir, g, tested(p.Args.Dir, files), p.Args.Files, cfg.Thresholds.Blast).Write(&b)
		text = b.String()
	case "tests":
		replyTests(req.ID, p.Args.Dir, p.Args.Files, p.Args.Base, p.Args.Uncommitted, p.Args.Ignore, sources)
		return
	default:
		text = "unknown tool: " + p.Name
	}
	reply(req.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": text}}})
}
