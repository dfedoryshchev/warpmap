package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/baseline"
	"github.com/dfedoryshchev/warpmap/internal/config"
	"github.com/dfedoryshchev/warpmap/internal/coverage"
	"github.com/dfedoryshchev/warpmap/internal/covreport"
	"github.com/dfedoryshchev/warpmap/internal/dashboard"
	"github.com/dfedoryshchev/warpmap/internal/deps"
	"github.com/dfedoryshchev/warpmap/internal/explain"
	"github.com/dfedoryshchev/warpmap/internal/gitcmd"
	"github.com/dfedoryshchev/warpmap/internal/graph"
	"github.com/dfedoryshchev/warpmap/internal/mcp"
	"github.com/dfedoryshchev/warpmap/internal/metrics"
	"github.com/dfedoryshchev/warpmap/internal/report"
	"github.com/dfedoryshchev/warpmap/internal/risk"
	"github.com/dfedoryshchev/warpmap/internal/sarif"
	"github.com/dfedoryshchev/warpmap/internal/signal"
	"github.com/dfedoryshchev/warpmap/internal/trace"
	"github.com/dfedoryshchev/warpmap/internal/workspace"
)

// version is the single source of truth for the release string: the CLI prints it and
// the MCP server reports it in the initialize handshake.
const version = "0.2.0"

// usage writes the command list to w - stdout when the user asked for help, stderr when
// warpmap is correcting them.
func usage(w io.Writer) {
	fmt.Fprintln(w, "warpmap: map a codebase before you change it")
	fmt.Fprintln(w, "usage: warpmap <command> [args]")
	fmt.Fprintln(w, "commands:")
	fmt.Fprintln(w, "  analyze <dir>          dependency graph (--json, --dot)")
	fmt.Fprintln(w, "  hotspots <dir>         rank files by churn x complexity (--months, default 6, or --commits N; --json; --by-package)")
	fmt.Fprintln(w, "  trace <dir> <file>     blast radius of a file (--depth)")
	fmt.Fprintln(w, "  dead <dir>             files nothing imports")
	fmt.Fprintln(w, "  cycles <dir>           import cycles")
	fmt.Fprintln(w, "  god <dir>              files with fan-in + fan-out of 20 or more (--all)")
	fmt.Fprintln(w, "  ownership <dir>        knowledge risk (bus factor) on hotspots (--json)")
	fmt.Fprintln(w, "  coupling <dir>         files that change together with no import between them (--json)")
	fmt.Fprintln(w, "  testgap <dir>          untested files ranked by blast radius (--json)")
	fmt.Fprintln(w, "  coverage <dir>         lines and functions that ran under the suite, from its report (--from file or --run; --hot, --wide; --json)")
	fmt.Fprintln(w, "  report <dir>           full audit, markdown, --json or --format sarif (-o file; --sarif, --deps file, repeatable)")
	fmt.Fprintln(w, "  dashboard <dir>        hotspot treemap as one html page (-o file)")
	fmt.Fprintln(w, "  collect <dir> -o <f>   the evidence in one folder you read before sending")
	fmt.Fprintln(w, "  baseline <dir>         save a snapshot for later comparison")
	fmt.Fprintln(w, "  diff <dir>             ratchet: better or worse since the baseline")
	fmt.Fprintln(w, "  risk <dir> <file>...   blast radius + test gaps for a change")
	fmt.Fprintln(w, "  tests <dir> <file>...  the test files a change can break (- for stdin, or --base ref; --uncommitted, --why, --ignore)")
	fmt.Fprintln(w, "  brief <dir> <file>     a context pack to hand an agent")
	fmt.Fprintln(w, "  hazards <dir>          where an agent edit is most likely to do damage (--json)")
	fmt.Fprintln(w, "  agents <dir>           the risk map as an AGENTS.md block (-o FILE updates its marked block)")
	fmt.Fprintln(w, "  badge <dir>            a shields.io endpoint json: the share of source files no test runs (-o FILE)")
	fmt.Fprintln(w, "  explain <dir>          narrate the top hotspot (LLM, offline fallback)")
	fmt.Fprintln(w, "  mcp                    run as an MCP server over stdio")
	fmt.Fprintln(w, "  help, version          this list, or the version")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "flags may be written before or after <dir>, so `warpmap report . -o audit.md`")
	fmt.Fprintln(w, "and `warpmap report -o audit.md .` are the same command.")
}

var sourceExt = map[string]bool{".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".py": true}

// rankedExt is what hotspots and ownership rank: churn and complexity need no
// parser. The graph commands keep sourceExt, because a file they cannot parse
// reads as one with no imports and every such file would turn up in `dead`.
var rankedExt = map[string]bool{
	".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".py": true,
	".go": true, ".cs": true, ".java": true, ".rb": true, ".rs": true, ".php": true,
	".swift": true, ".kt": true, ".kts": true, ".scala": true,
	".c": true, ".h": true, ".cpp": true, ".cc": true, ".cxx": true, ".hpp": true,
}

// parseArgs parses args with fset and returns the positional arguments in the
// order they were written, wherever the flags sit among them.
//
// flag.Parse stops at the first non-flag argument, and every command here is
// spelled `<command> <dir> ...`, so a flag written after the directory - which
// is the order the readme and `warpmap help` document - was swallowed into
// fset.Args() and never looked at. the command then ran with its defaults and
// exited 0: `report <dir> -o audit.md` printed the audit to stdout and wrote no
// file, `analyze <dir> --json` printed the one-line summary, and `-n` capped
// nothing. an answer that looks like the one that was asked for, but is not, is
// the failure this tool exists to prevent.
//
// each pass lifts the first positional off the front and re-parses what follows,
// which leaves the flag package itself to decide which flags take a value. an
// explicit `--` still ends the flags: everything after it is held back and
// returned verbatim, so a file named like a flag stays a file.
func parseArgs(fset *flag.FlagSet, args []string) []string {
	var tail []string
	for i, a := range args {
		if a == "--" {
			args, tail = args[:i], args[i+1:]
			break
		}
	}
	var positional []string
	for len(args) > 0 {
		fset.Parse(args)
		rest := fset.Args()
		if len(rest) == 0 {
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
	return append(positional, tail...)
}

// arg reads one positional by index, or "" when it was not given - fset.Arg's
// contract, over the slice parseArgs returns.
func arg(positional []string, i int) string {
	if i >= len(positional) {
		return ""
	}
	return positional[i]
}

// loadConfig reads the project's warpmap.json. A broken one stops the command
// rather than being analysed around: the numbers decide what the tool reports,
// so guessing them is worse than saying so.
func loadConfig(dir string) config.Config {
	c, err := config.Load(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", config.FileName, err)
		os.Exit(2)
	}
	return c
}

func sourceFiles(dir string) []string { return walk(dir, sourceExt) }

func rankedFiles(dir string) []string { return walk(dir, rankedExt) }

func walk(dir string, exts map[string]bool) []string {
	cfg := loadConfig(dir)
	ignoredDir := map[string]bool{}
	// the walk's own path is what gets matched, relative to the project, so a
	// pattern means the same thing however the caller spelled the dir. a git
	// listing hands over files, not directories, so every parent of a file is
	// matched as well, or `dist` would only ever skip a file named dist.
	ignored := func(r string) bool {
		for i := 0; i < len(r); i++ {
			if r[i] != '/' {
				continue
			}
			ig, seen := ignoredDir[r[:i]]
			if !seen {
				ig = cfg.Ignored(r[:i])
				ignoredDir[r[:i]] = ig
			}
			if ig {
				return true
			}
		}
		return cfg.Ignored(r)
	}
	var out []string
	var fromGit func(root string) bool
	var onDisk func(root string)
	fromGit = func(root string) bool {
		entries, ok := gitFiles(root)
		if !ok {
			return false
		}
		for _, e := range entries {
			p := filepath.Join(root, filepath.FromSlash(strings.TrimSuffix(e, "/")))
			fi, err := os.Lstat(p)
			if err != nil || ignored(rel(dir, p)) {
				continue
			}
			if !fi.IsDir() {
				if exts[filepath.Ext(p)] {
					out = append(out, p)
				}
				continue
			}
			// git lists a nested repo or a submodule as one entry and never looks
			// inside it, so its files have to come from its own git.
			if hasGit(p) && !fromGit(p) {
				onDisk(p)
			}
		}
		return true
	}
	onDisk = func(root string) {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if p != root && ignored(rel(dir, p)) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.IsDir() {
				if exts[filepath.Ext(p)] {
					out = append(out, p)
				}
				return nil
			}
			if p != root && hasGit(p) && fromGit(p) {
				return filepath.SkipDir
			}
			return nil
		})
	}
	if !fromGit(dir) {
		onDisk(dir)
	}
	sortWalkOrder(out)
	return out
}

func hasGit(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// gitFiles asks git for the files under dir, relative to it: tracked ones plus
// untracked ones .gitignore does not drop. ok is false when dir is not in a
// repo, when git is not installed, and when the repo it sits in ignores dir
// itself - a folder of clones kept out of an outer repo lists empty there, and
// has to be walked for the repos inside it instead.
func gitFiles(dir string) (entries []string, ok bool) {
	out, err := gitcmd.Command(dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		return nil, false
	}
	for _, e := range strings.Split(string(out), "\x00") {
		if e != "" {
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 && gitcmd.Command(dir, "check-ignore", "-q", ".").Run() == nil {
		return nil, false
	}
	return entries, true
}

// sortWalkOrder puts files in the order filepath.WalkDir visits them. git
// reports tracked and untracked files as two separately sorted runs, and ties
// in a ranking keep list order, so without it the same project could rank
// differently depending on what had been committed yet.
func sortWalkOrder(files []string) {
	key := func(p string) string { return strings.ReplaceAll(filepath.ToSlash(p), "/", "\x00") }
	sort.SliceStable(files, func(i, j int) bool { return key(files[i]) < key(files[j]) })
}

// rel turns a path the source walk produced into the one spelling every
// command prints: relative to the analysed directory, forward slashes. half of
// them used to print the walk's own path, so the same file read as
// `..\proj\src\a.ts` from hotspots and `src/a.ts` from testgap, and neither the
// eye nor a grep could match the two. it wants the walk's path; a path that is
// already relative to the project would be relativised a second time.
func rel(dir, f string) string {
	r, err := filepath.Rel(dir, f)
	if err != nil {
		return filepath.ToSlash(f)
	}
	return filepath.ToSlash(r)
}

const defaultMonths = 6

// windowFlags holds --months and --commits, which each name a churn window the
// other cannot share. commits is 0 until --commits is given.
type windowFlags struct {
	months, commits int
	monthsSet       bool
}

type monthsValue struct{ w *windowFlags }

func (m monthsValue) String() string {
	if m.w == nil {
		return strconv.Itoa(defaultMonths)
	}
	return strconv.Itoa(m.w.months)
}

func (m monthsValue) Set(s string) error {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return errors.New("want a whole number of months, 1 or more")
	}
	if m.w.commits > 0 {
		return errors.New("--months and --commits both set the churn window; give one")
	}
	m.w.months, m.w.monthsSet = n, true
	return nil
}

type commitsValue struct{ w *windowFlags }

func (c commitsValue) String() string {
	if c.w == nil || c.w.commits == 0 {
		return "0"
	}
	return strconv.Itoa(c.w.commits)
}

func (c commitsValue) Set(s string) error {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return errors.New("want a whole number of commits, 1 or more")
	}
	if c.w.monthsSet {
		return errors.New("--months and --commits both set the churn window; give one")
	}
	c.w.commits = n
	return nil
}

func (w *windowFlags) since() metrics.Since {
	return metrics.Since{Months: w.months, Commits: w.commits}
}

// monthsFlag registers --months and --commits, how far back churn reads, on
// every command that ranks by it.
func monthsFlag(fset *flag.FlagSet) *windowFlags {
	w := &windowFlags{months: defaultMonths}
	fset.Var(monthsValue{w}, "months", "how many months of git history churn reads (default 6)")
	fset.Var(commitsValue{w}, "commits", "read the latest N commits of git history instead of N months")
	return w
}

func hotspotsCmd(args []string) int {
	fset := flag.NewFlagSet("hotspots", flag.ExitOnError)
	top := fset.Int("n", 15, "how many to show")
	asJSON := fset.Bool("json", false, "print the ranking as json")
	byPackage := fset.Bool("by-package", false, "rank each workspace package on its own scale")
	months := monthsFlag(fset)
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap hotspots <dir>")
		return 2
	}
	files := rankedFiles(dir)
	churn, window := metrics.ProjectChurn(dir, files, months.since())
	ranked, column := rankHotspots(dir, files, churn)
	fmt.Fprintln(os.Stderr, window.Note(ranked))
	if *byPackage {
		ws := workspace.Load(dir)
		if ws.Found() {
			printPackageHotspots(dir, ws, ranked, column, *top, *asJSON)
			return 0
		}
		fmt.Fprintln(os.Stderr, "by package: no workspace packages here (package.json `workspaces`, pnpm-workspace.yaml); ranking the project as one")
	}
	if *asJSON {
		writeJSON(os.Stdout, struct {
			Measure  string       `json:"measure"`
			Hotspots []hotspotRow `json:"hotspots"`
		}{column, hotspotRows(dir, ranked, *top)})
		return 0
	}
	printHotspots(dir, ranked, column, *top, "")
	return 0
}

type hotspotRow struct {
	File       string  `json:"file"`
	Score      float64 `json:"score"`
	Churn      int     `json:"churn"`
	Complexity int     `json:"complexity"`
	LOC        int     `json:"loc"`
}

func hotspotRows(dir string, ranked []metrics.Hotspot, top int) []hotspotRow {
	rows := []hotspotRow{}
	for _, h := range ranked[:min(top, len(ranked))] {
		rows = append(rows, hotspotRow{rel(dir, h.File), h.Score, h.Churn, h.Complexity, h.LOC})
	}
	return rows
}

func printHotspots(dir string, ranked []metrics.Hotspot, column string, top int, indent string) {
	for _, h := range ranked[:min(top, len(ranked))] {
		fmt.Printf("%s%.3f  churn=%-3d %s=%-4d %s\n", indent, h.Score, h.Churn, column, h.Complexity, rel(dir, h.File))
	}
}

// printPackageHotspots groups the project ranking by workspace package, rescores
// each group on its own scale and caps it at top rows. Packages come in the order
// of their hottest file in the project ranking; files in no package come last.
func printPackageHotspots(dir string, ws workspace.Workspace, ranked []metrics.Hotspot, column string, top int, asJSON bool) {
	var order []string
	groups := map[string][]metrics.Hotspot{}
	for _, h := range ranked {
		p := ws.Package(rel(dir, h.File))
		if _, seen := groups[p]; !seen && p != "" {
			order = append(order, p)
		}
		groups[p] = append(groups[p], h)
	}
	if _, ok := groups[""]; ok {
		order = append(order, "")
	}
	type pkg struct {
		Package  string       `json:"package"`
		Files    int          `json:"files"`
		Churn    int          `json:"churn"`
		Hotspots []hotspotRow `json:"hotspots"`
	}
	out := []pkg{}
	for _, p := range order {
		rows := metrics.Rescale(groups[p])
		churn := 0
		for _, h := range rows {
			churn += h.Churn
		}
		if asJSON {
			out = append(out, pkg{p, len(rows), churn, hotspotRows(dir, rows, top)})
			continue
		}
		name := p
		if name == "" {
			name = "(outside any package)"
		}
		fmt.Printf("%s  %d files, churn %d\n", name, len(rows), churn)
		printHotspots(dir, rows, column, top, "  ")
	}
	if asJSON {
		writeJSON(os.Stdout, struct {
			Measure  string `json:"measure"`
			Packages []pkg  `json:"packages"`
		}{column, out})
	}
}

// rankHotspots takes complexity from lizard when it is on PATH and from the
// internal measure otherwise. The two are different numbers, so stderr names the
// one that ran and the column it is printed under: cx or ccn.
func rankHotspots(dir string, files []string, churn metrics.Churn) ([]metrics.Hotspot, string) {
	const internal = "complexity: internal (cx = lines of code + 3 x branch keywords)"
	bin, err := exec.LookPath("lizard")
	if err != nil {
		fmt.Fprintln(os.Stderr, internal+"; lizard on PATH gives cyclomatic complexity instead")
		return metrics.Hotspots(dir, files, churn), "cx"
	}
	ranked, err := metrics.LizardHotspots(bin, dir, files, churn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s; lizard is on PATH but failed: %v\n", internal, err)
		return metrics.Hotspots(dir, files, churn), "cx"
	}
	fmt.Fprintln(os.Stderr, "complexity: lizard (ccn = cyclomatic complexity, summed over each file's functions)")
	return ranked, "ccn"
}

// relGraph re-spells every path in g the way `rel` spells one: relative to the
// analysed directory, forward slashes.
//
// The graph itself is keyed by the walk's own paths, and it has to be - those
// are the names that get opened, resolved against each other and matched, so
// nothing but the printing may be respelled. `analyze` is where that leaked.
// Its two machine-readable forms encoded the graph as built, so they were the
// only output naming a file differently from every other command: `src/a.ts`
// from hotspots, `..\proj\src\a.ts` or a full absolute path from here. Nothing
// downstream could join the two, and naming the project absolutely - which is
// how a script and the ci action name one - put the analysing machine's own
// directory layout into a file meant to be handed to somebody else.
//
// A nil slice stays nil, so an empty project still encodes the shape it always
// did and a consumer that already handles it keeps working.
func relGraph(dir string, g graph.Graph) graph.Graph {
	var out graph.Graph
	if g.Files != nil {
		out.Files = make([]string, 0, len(g.Files))
		for _, f := range g.Files {
			out.Files = append(out.Files, rel(dir, f))
		}
	}
	if g.Edges != nil {
		out.Edges = make([]graph.Edge, 0, len(g.Edges))
		for _, e := range g.Edges {
			out.Edges = append(out.Edges, graph.Edge{From: rel(dir, e.From), To: rel(dir, e.To), TypeOnly: e.TypeOnly})
		}
	}
	return out
}

func writeGraphJSON(w io.Writer, dir string, g graph.Graph) error {
	return writeJSON(w, relGraph(dir, g))
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func analyzeCmd(args []string) int {
	fset := flag.NewFlagSet("analyze", flag.ExitOnError)
	asJSON := fset.Bool("json", false, "print the full graph as json")
	asDot := fset.Bool("dot", false, "print the graph as graphviz dot")
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap analyze <dir>")
		return 2
	}
	g := graph.Build(sourceFiles(dir))
	switch {
	case *asJSON:
		writeGraphJSON(os.Stdout, dir, g)
	case *asDot:
		fmt.Print(graph.ToDot(relGraph(dir, g)))
	default:
		fmt.Printf("%d files, %d import edges\n", len(g.Files), len(g.Edges))
	}
	return 0
}

func traceCmd(args []string) int {
	fset := flag.NewFlagSet("trace", flag.ExitOnError)
	depth := fset.Int("depth", 0, "limit how many import hops to walk (0 = all)")
	positional := parseArgs(fset, args)
	dir := arg(positional, 0)
	file := arg(positional, 1)
	if dir == "" || file == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap trace <dir> <file>")
		return 2
	}
	target := filepath.Join(dir, file)
	g := graph.Build(sourceFiles(dir))
	if code := refuseMissing(g, dir, file); code != 0 {
		return code
	}
	affected := trace.BlastRadius(g, target, *depth)
	shipped, tests := trace.Split(dir, affected)
	fmt.Printf("%d files depend on %s (%s)\n", len(affected), file, trace.Counts(len(shipped), len(tests)))
	for _, f := range shipped {
		fmt.Printf("  %s\n", rel(dir, f))
	}
	if len(tests) > 0 {
		fmt.Println("  tests:")
		for _, f := range tests {
			fmt.Printf("    %s\n", rel(dir, f))
		}
	}
	return 0
}

// refuseMissing exits non-zero for a file the graph does not hold: a mistyped or
// renamed path has no dependents, which reads as a safe change.
func refuseMissing(g graph.Graph, dir string, files ...string) int {
	missing := g.Missing(dir, files)
	if len(missing) == 0 {
		return 0
	}
	for _, f := range missing {
		fmt.Fprintf(os.Stderr, "%s is not in the graph of %s\n", f, dir)
	}
	return 2
}

func deadCmd(args []string) int {
	fset := flag.NewFlagSet("dead", flag.ExitOnError)
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap dead <dir>")
		return 2
	}
	orphans := graph.Orphans(dir, graph.Build(sourceFiles(dir)))
	fmt.Printf("%d files nothing imports (candidate dead code):\n", len(orphans))
	for _, f := range orphans {
		fmt.Printf("  %s\n", rel(dir, f))
	}
	return 0
}

func cyclesCmd(args []string) int {
	fset := flag.NewFlagSet("cycles", flag.ExitOnError)
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap cycles <dir>")
		return 2
	}
	cycles := graph.Cycles(graph.Build(sourceFiles(dir)))
	if len(cycles) == 0 {
		fmt.Println("0 import cycles:")
		return 0
	}
	fmt.Printf("%d import cycles, largest %d files:\n", len(cycles), len(cycles[0].Files))
	for _, c := range cycles {
		files := make([]string, len(c.Files))
		for i, f := range c.Files {
			files[i] = rel(dir, f)
		}
		if c.Ring {
			fmt.Printf("  %s\n", strings.Join(files, " -> "))
		} else {
			fmt.Printf("  %d files importing each other: %s\n", len(files), strings.Join(files, ", "))
		}
	}
	return 0
}

func godCmd(args []string) int {
	fset := flag.NewFlagSet("god", flag.ExitOnError)
	top := fset.Int("n", 15, "how many to show")
	all := fset.Bool("all", false, "rank every file with an import edge, not only the god modules")
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap god <dir>")
		return 2
	}
	g := graph.Build(sourceFiles(dir))
	var mods []graph.Module
	barrels := 0
	if *all {
		mods = graph.GodModules(g)
		fmt.Println("files too many things depend on, or that depend on too much:")
	} else {
		mods, barrels = graph.Gods(g)
		if len(mods) == 0 && barrels == 0 {
			fmt.Printf("no file has fan-in + fan-out of %d or more; --all ranks them anyway\n", graph.GodThreshold)
		} else if len(mods) == 0 {
			fmt.Printf("no file but a re-export barrel has fan-in + fan-out of %d or more\n", graph.GodThreshold)
		} else {
			fmt.Printf("god modules, fan-in + fan-out of %d or more:\n", graph.GodThreshold)
		}
	}
	limit := *top
	if limit > len(mods) {
		limit = len(mods)
	}
	for _, m := range mods[:limit] {
		fmt.Printf("  in=%-3d out=%-3d %s\n", m.FanIn, m.FanOut, rel(dir, m.File))
	}
	if barrels > 0 {
		unit := "barrels"
		if barrels == 1 {
			unit = "barrel"
		}
		fmt.Printf("%d re-export %s left out; --all ranks them anyway\n", barrels, unit)
	}
	return 0
}

func testgapCmd(args []string) int {
	fset := flag.NewFlagSet("testgap", flag.ExitOnError)
	top := fset.Int("n", 15, "how many to show")
	asJSON := fset.Bool("json", false, "print the ranking as json")
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap testgap <dir>")
		return 2
	}
	files := sourceFiles(dir)
	ran, from, note := covreport.Tested(dir, files)
	fmt.Fprintln(os.Stderr, note)
	gaps := risk.TestGaps(dir, graph.Build(files), ran)
	testedBy := "imports"
	if ran != nil {
		testedBy = from
	}
	limit := *top
	if limit > len(gaps) {
		limit = len(gaps)
	}
	typesOnly := 0
	for _, gap := range gaps {
		if gap.TypesOnly {
			typesOnly++
		}
	}
	if *asJSON {
		type row struct {
			File      string `json:"file"`
			Blast     int    `json:"blast"`
			Direct    int    `json:"direct"`
			TypesOnly bool   `json:"types_only,omitempty"`
		}
		rows := []row{}
		for _, gap := range gaps[:limit] {
			rows = append(rows, row{rel(dir, gap.File), gap.Blast, gap.Direct, gap.TypesOnly})
		}
		writeJSON(os.Stdout, struct {
			TestedBy  string `json:"tested_by"`
			Untested  int    `json:"untested"`
			TypesOnly int    `json:"types_only"`
			Files     []row  `json:"files"`
		}{testedBy, len(gaps) - typesOnly, typesOnly, rows})
		return 0
	}
	fmt.Printf("%d untested files", len(gaps)-typesOnly)
	if typesOnly > 0 {
		fmt.Printf(" and %d that tests import only for types", typesOnly)
	}
	fmt.Println("; the riskiest (highest blast radius) first - test these before you change them:")
	for _, gap := range gaps[:limit] {
		line := fmt.Sprintf("  blast=%-4d direct=%-3d %s", gap.Blast, gap.Direct, rel(dir, gap.File))
		if gap.TypesOnly {
			line += "  (" + risk.TypesOnlyTag + ")"
		}
		fmt.Println(line)
	}
	return 0
}

func briefCmd(args []string) int {
	fset := flag.NewFlagSet("brief", flag.ExitOnError)
	months := monthsFlag(fset)
	rest := parseArgs(fset, args)
	if len(rest) < 2 {
		fmt.Fprintln(os.Stderr, "usage: warpmap brief <dir> <file>  (a context pack to hand an agent)")
		return 2
	}
	dir, file := rest[0], rest[1]
	abs := filepath.Join(dir, file)
	files := sourceFiles(dir)
	g := graph.Build(files)
	churn, window := metrics.ProjectChurn(dir, files, months.since())
	ranked := metrics.Hotspots(dir, files, churn)
	fmt.Fprintln(os.Stderr, window.Note(ranked))
	rank, h := 0, metrics.Hotspot{}
	for i, r := range ranked {
		if r.File == abs {
			rank, h = i+1, r
			break
		}
	}
	untested := map[string]bool{}
	for _, f := range coverage.Untested(dir, g) {
		untested[f] = true
	}
	blast := trace.BlastRadius(g, abs, 0)
	owners := metrics.Owners(abs)

	fmt.Printf("# brief: %s\n\n", file)
	fmt.Printf("- hotspot rank: %d of %d (churn %d, complexity %d)\n", rank, len(ranked), h.Churn, h.Complexity)
	fmt.Printf("- blast radius: %d files depend on this - changing it can ripple widely\n", len(blast))
	fmt.Printf("- authors who have touched it: %d%s\n", len(owners), map[bool]string{true: " (bus factor 1)", false: ""}[len(owners) == 1])
	fmt.Printf("- has a test importing it: %v\n", !untested[abs])
	if len(blast) > 0 {
		shown := blast[:min(8, len(blast))]
		fmt.Printf("\n%d of the %d dependents, alphabetically:\n", len(shown), len(blast))
		for _, b := range shown {
			fmt.Printf("  - %s\n", rel(dir, b))
		}
	}
	return 0
}

func explainCmd(args []string) int {
	fset := flag.NewFlagSet("explain", flag.ExitOnError)
	top := fset.Int("n", 1, "how many hotspots to explain")
	months := monthsFlag(fset)
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap explain <dir>  (set ANTHROPIC_API_KEY + WARPMAP_MODEL, or runs offline)")
		return 2
	}
	files := sourceFiles(dir)
	churn, window := metrics.ProjectChurn(dir, files, months.since())
	g := graph.Build(files)
	ranked := metrics.Hotspots(dir, files, churn)
	fmt.Fprintln(os.Stderr, window.Note(ranked))
	opts := explain.Options{Model: os.Getenv("WARPMAP_MODEL"), APIKey: os.Getenv("ANTHROPIC_API_KEY")}
	limit := *top
	if limit > len(ranked) {
		limit = len(ranked)
	}
	for _, h := range ranked[:limit] {
		blast := len(trace.BlastRadius(g, h.File, 0))
		name := rel(dir, h.File)
		fmt.Printf("\n## %s\n%s\n", name, explain.Hotspot(name, h.Churn, h.Complexity, blast, opts))
	}
	return 0
}

func riskCmd(args []string) int {
	fset := flag.NewFlagSet("risk", flag.ExitOnError)
	skipMissing := fset.Bool("skip-missing", false, "assess the files the graph holds and name the rest instead of failing")
	rest := parseArgs(fset, args)
	if len(rest) < 2 {
		fmt.Fprintln(os.Stderr, "usage: warpmap risk <dir> <file>...  (the files you are about to change)")
		return 2
	}
	dir, changed := rest[0], rest[1:]
	blastLimit := loadConfig(dir).Thresholds.Blast
	files := sourceFiles(dir)
	g := graph.Build(files)
	if *skipMissing {
		var kept []string
		for _, f := range changed {
			if len(g.Missing(dir, []string{f})) > 0 {
				fmt.Fprintf(os.Stderr, "%s is not in the graph, not assessed\n", f)
				continue
			}
			kept = append(kept, f)
		}
		changed = kept
	} else if code := refuseMissing(g, dir, changed...); code != 0 {
		return code
	}
	ran, _, note := covreport.Tested(dir, files)
	fmt.Fprintln(os.Stderr, note)
	a := risk.Assess(dir, g, ran, changed, blastLimit)
	a.Write(os.Stdout)
	if a.Risky > 0 {
		return 1
	}
	return 0
}

func ownershipCmd(args []string) int {
	fset := flag.NewFlagSet("ownership", flag.ExitOnError)
	top := fset.Int("n", 15, "how many hotspots to check")
	asJSON := fset.Bool("json", false, "print the author counts as json")
	months := monthsFlag(fset)
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap ownership <dir>")
		return 2
	}
	files := rankedFiles(dir)
	commits, window := metrics.ProjectCommits(dir, files, months.since())
	ranked, _ := rankHotspots(dir, files, metrics.ChurnOf(commits))
	fmt.Fprintln(os.Stderr, window.Note(ranked))
	authors := len(metrics.Authors(commits))
	limit := *top
	if limit > len(ranked) {
		limit = len(ranked)
	}
	if *asJSON {
		type row struct {
			File    string `json:"file"`
			Authors int    `json:"authors"`
		}
		rows := []row{}
		for _, h := range ranked[:limit] {
			rows = append(rows, row{rel(dir, h.File), len(metrics.Owners(h.File))})
		}
		writeJSON(os.Stdout, struct {
			WindowAuthors int   `json:"window_authors"`
			Hotspots      []row `json:"hotspots"`
		}{authors, rows})
		return 0
	}
	if authors == 1 {
		fmt.Println(report.OneAuthor)
		return 0
	}
	fmt.Println("hotspots by knowledge spread (bus-factor-1 = only one person has touched it):")
	for _, h := range ranked[:limit] {
		owners := metrics.Owners(h.File)
		note := ""
		if len(owners) == 1 {
			note = "  <- bus factor 1"
		}
		fmt.Printf("  authors=%-2d %s%s\n", len(owners), rel(dir, h.File), note)
	}
	return 0
}

func couplingCmd(args []string) int {
	fset := flag.NewFlagSet("coupling", flag.ExitOnError)
	top := fset.Int("n", 15, "how many pairs to show")
	asJSON := fset.Bool("json", false, "print the pairs as json")
	months := monthsFlag(fset)
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap coupling <dir>")
		return 2
	}
	files := rankedFiles(dir)
	commits, window := metrics.ProjectCommits(dir, files, months.since())
	if window.Err != nil {
		fmt.Fprintln(os.Stderr, "coupling: no git history to read here")
	} else {
		fmt.Fprintf(os.Stderr, "coupling: %s, %d of them not counted for changing more than %d files\n",
			window.Span(), metrics.LargeCommits(commits), metrics.CouplingMaxFiles)
	}
	for _, f := range files {
		if !sourceExt[filepath.Ext(f)] {
			fmt.Fprintln(os.Stderr, "coupling: imports are read in ts, tsx, js, jsx and py files only; a pair in another language is listed whether or not an import joins it")
			break
		}
	}
	pairs := metrics.HiddenCoupling(dir, files, graph.Build(files), commits)
	pairs = pairs[:max(0, min(*top, len(pairs)))]
	if *asJSON {
		writeJSON(os.Stdout, struct {
			Pairs []report.Coupled `json:"pairs"`
		}{report.CoupledPairs(pairs)})
		return 0
	}
	if len(pairs) == 0 {
		fmt.Printf("no two files changed together in %d or more commits at a score of %.2f or more\n",
			metrics.CouplingMinShared, metrics.CouplingMinScore)
		return 0
	}
	fmt.Printf("files that change together, %d or more shared commits at a score of %.2f or more (pairs an import joins left out):\n",
		metrics.CouplingMinShared, metrics.CouplingMinScore)
	for _, p := range pairs {
		fmt.Printf("  %.2f  together=%d/%-3d %s + %s\n", p.Score, p.Shared, min(p.ChangesA, p.ChangesB), p.A, p.B)
	}
	return 0
}

func diffCmd(args []string) int {
	fset := flag.NewFlagSet("diff", flag.ExitOnError)
	failOn := fset.String("fail-on", "risk", "what exits 1: risk (a structural regression) or warn (net complexity growth too)")
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" || (*failOn != "risk" && *failOn != "warn") {
		fmt.Fprintln(os.Stderr, "usage: warpmap diff <dir> [--fail-on risk|warn]  (compares against .warpmap/baseline.json)")
		return 2
	}
	before, err := baseline.Load(dir)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "no baseline; run `warpmap baseline %s` first\n", dir)
		return 2
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot read baseline %s: %v\n", baseline.Path(dir), err)
		return 2
	}
	files := sourceFiles(dir)
	d := baseline.Compare(before, baseline.Capture(dir, files))
	fmt.Printf("since baseline: edges %+d, cycles %+d, orphans %+d, god-modules %+d, net complexity %+d\n",
		d.Edges, d.Cycles, d.Orphans, d.GodModules, d.Net)
	if len(d.Worsened) > 0 {
		fmt.Printf("%d files got more complex:\n", len(d.Worsened))
		// not rel(): a baseline snapshot already stores its keys relative to the
		// project and slashed, so these are in the wanted spelling already.
		for _, c := range d.Worsened[:min(5, len(d.Worsened))] {
			fmt.Printf("  +%d  %s\n", c.After-c.Before, c.File)
		}
	}
	if n := len(d.TestsGrew); n == 1 {
		fmt.Println("1 test file grew (not part of the verdict)")
	} else if n > 1 {
		fmt.Printf("%d test files grew (not part of the verdict)\n", n)
	}
	printFunctionChanges(dir, before.Functions, files)
	printModuleDeps(dir, d)
	switch {
	case d.RiskUp():
		fmt.Println("verdict: RISK UP - this change made the codebase harder to work on safely")
		return 1
	case d.Warn():
		var why []string
		for _, t := range d.Terms() {
			if t.Tripped {
				why = append(why, warnReason[t.Name])
			}
		}
		fmt.Printf("verdict: WARN - %s; read the list above\n", strings.Join(why, ", and "))
		if *failOn == "warn" {
			return 1
		}
		return 0
	}
	fmt.Println("verdict: ok - no net degradation")
	return 0
}

var warnReason = map[string]string{
	"complexity":       "the code grew more complex on balance",
	"new-dependencies": "a module started importing one it did not import before",
}

const shownModuleDeps = 10

func printModuleDeps(dir string, d baseline.Diff) {
	if d.DepsUnknown {
		fmt.Fprintf(os.Stderr, "new dependencies: unavailable - the baseline holds no import list; `warpmap baseline --force %s` takes one\n", dir)
		return
	}
	if len(d.NewDeps) == 0 {
		return
	}
	heading := fmt.Sprintf("%d new dependencies", len(d.NewDeps))
	if len(d.NewDeps) == 1 {
		heading = "1 new dependency"
	}
	fmt.Printf("%s between modules (a module is a directory), most depended-on target first:\n", heading)
	for _, m := range d.NewDeps[:min(shownModuleDeps, len(d.NewDeps))] {
		imports := "1 import"
		if m.Imports > 1 {
			imports = fmt.Sprintf("%d imports, first", m.Imports)
		}
		noun := "dependents"
		if m.Dependents == 1 {
			noun = "dependent"
		}
		note := ""
		switch {
		case m.TypeOnly:
			note = " - types only, not part of the verdict"
		case m.NewModule:
			note = " - a module new since the baseline, not part of the verdict"
		}
		fmt.Printf("  %s -> %s  %s %s -> %s; %s has %d shipped %s%s\n",
			m.From, m.To, imports, m.FromFile, m.ToFile, m.To, m.Dependents, noun, note)
	}
	if len(d.NewDeps) > shownModuleDeps {
		fmt.Printf("  and %d more\n", len(d.NewDeps)-shownModuleDeps)
	}
}

// captureFunctions measures each function with lizard when it is on PATH. With
// no list it says why: lizard is absent, or it failed.
func captureFunctions(dir string, files []string) ([]baseline.Function, string) {
	bin, err := exec.LookPath("lizard")
	if err != nil {
		return nil, "lizard is not on PATH"
	}
	fns, err := baseline.CaptureFunctions(bin, dir, files)
	if err != nil {
		return nil, fmt.Sprintf("lizard is on PATH but failed: %v", err)
	}
	return fns, ""
}

const shownFunctions = 10

func printFunctionChanges(dir string, before []baseline.Function, files []string) {
	if before == nil {
		fmt.Fprintf(os.Stderr, "per-function: unavailable - the baseline holds no per-function data; `warpmap baseline --force %s` with lizard on PATH takes it\n", dir)
		return
	}
	after, why := captureFunctions(dir, files)
	if after == nil {
		fmt.Fprintf(os.Stderr, "per-function: unavailable - %s\n", why)
		return
	}
	changes := baseline.CompareFunctions(before, after)
	if len(changes) == 0 {
		return
	}
	fmt.Printf("%d functions new or grown:\n", len(changes))
	for _, c := range changes[:min(shownFunctions, len(changes))] {
		a := c.After
		if c.Before == nil {
			fmt.Printf("  added  %s %s - %d arguments, %d lines, CCN %d\n", a.File, a.Name, a.Params, a.Length, a.CCN)
			continue
		}
		b := c.Before
		fmt.Printf("  grown  %s %s - arguments %d -> %d, lines %d -> %d, CCN %d -> %d\n",
			a.File, a.Name, b.Params, a.Params, b.Length, a.Length, b.CCN, a.CCN)
	}
	if len(changes) > shownFunctions {
		fmt.Printf("  and %d more\n", len(changes)-shownFunctions)
	}
}

func baselineCmd(args []string) int {
	fset := flag.NewFlagSet("baseline", flag.ExitOnError)
	force := fset.Bool("force", false, "replace an existing baseline")
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap baseline [--force] <dir>")
		return 2
	}
	if info, err := os.Stat(baseline.Path(dir)); err == nil && !*force {
		fmt.Fprintf(os.Stderr, "baseline already exists (saved %s); `warpmap baseline --force %s` replaces it\n",
			info.ModTime().Format("2006-01-02 15:04"), dir)
		return 2
	}
	files := sourceFiles(dir)
	snap := baseline.Capture(dir, files)
	var why string
	if snap.Functions, why = captureFunctions(dir, files); snap.Functions == nil {
		fmt.Fprintf(os.Stderr, "per-function: not saved - %s\n", why)
	}
	if err := baseline.Save(dir, snap); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("baseline saved: %d files, %d edges, %d cycles, %d god-modules\n",
		snap.Files, snap.Edges, snap.Cycles, snap.GodModules)
	return 0
}

func reportCmd(args []string) int {
	fset := flag.NewFlagSet("report", flag.ExitOnError)
	out := fset.String("o", "", "write to a file instead of stdout")
	asJSON := fset.Bool("json", false, "render the audit as json for the evidence pack")
	format := fset.String("format", "", "markdown, json, or sarif (warpmap's own findings as SARIF 2.1.0)")
	var scans pathList
	fset.Var(&scans, "sarif", "read findings from a SARIF file a scanner wrote; repeat for more")
	var depFiles pathList
	fset.Var(&depFiles, "deps", "read an SBOM or a vulnerability report (CycloneDX, SPDX, Grype or OSV-Scanner JSON); repeat for more")
	months := monthsFlag(fset)
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap report <dir>")
		return 2
	}
	switch {
	case *asJSON && *format == "":
		*format = "json"
	case *format == "":
		*format = "markdown"
	}
	if *format != "markdown" && *format != "json" && *format != "sarif" {
		fmt.Fprintf(os.Stderr, "--format %q: want markdown, json or sarif\n", *format)
		return 2
	}
	if *asJSON && *format != "json" {
		fmt.Fprintf(os.Stderr, "--json and --format %s ask for two formats\n", *format)
		return 2
	}
	for _, given := range []struct {
		flag  string
		paths pathList
	}{{"sarif", scans}, {"deps", depFiles}} {
		for _, p := range given.paths {
			if _, err := os.Stat(p); err != nil {
				fmt.Fprintf(os.Stderr, "--%s %s: %v\n", given.flag, p, err)
				return 2
			}
		}
	}
	r := buildReport(dir, months.since(), depFiles, scans...)
	doc := r.Markdown()
	if *format != "markdown" {
		render := r.JSON
		if *format == "sarif" {
			render = r.SARIF
		}
		raw, err := render()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		doc = string(raw)
	}
	if *out != "" {
		if err := os.WriteFile(*out, []byte(doc), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	} else {
		fmt.Print(doc)
	}
	return 0
}

// pathList is a flag given once per path.
type pathList []string

func (p *pathList) String() string { return strings.Join(*p, ",") }

func (p *pathList) Set(s string) error {
	*p = append(*p, s)
	return nil
}

// buildReport is the audit `report` and `collect` both write, with the run
// facts only the command knows put into its scope. The findings in each SARIF
// log follow the coverage report's, and are joined with the hotspots; the
// advisories in the dependency files follow those.
func buildReport(dir string, since metrics.Since, depFiles []string, scans ...string) report.Report {
	files := sourceFiles(dir)
	commits, window := metrics.ProjectCommits(dir, files, since)
	scanners := sarif.Load(scans)
	set := deps.Load(dir, depFiles)
	adapters := append([]signal.Adapter{&covreport.Adapter{}}, scanners...)
	r := report.Build(dir, files, metrics.ChurnOf(commits), commits, append(adapters, set.Adapters()...)...)
	if len(depFiles) > 0 {
		r.Deps = &set
	}
	if len(scans) > 0 {
		tools := make([]string, len(scanners))
		for i, s := range scanners {
			tools[i] = s.Tool()
		}
		r.JoinHotspots(tools)
	}
	fmt.Fprintln(os.Stderr, window.Note(r.Hotspots))
	r.Version = version
	r.Window = window
	ranked := rankedFiles(dir)
	a := assessHazards(dir, r.Hotspots, commits, window, ranked)
	r.Hazards = &a
	for _, f := range ranked {
		if !sourceExt[filepath.Ext(f)] {
			r.Unparsed = append(r.Unparsed, f)
		}
	}
	return r
}

// dashboardCmd renders the hotspot ranking as one html page. It follows
// report's convention: stdout unless -o names a file.
func dashboardCmd(args []string) int {
	fset := flag.NewFlagSet("dashboard", flag.ExitOnError)
	out := fset.String("o", "", "write to a file instead of stdout")
	months := monthsFlag(fset)
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap dashboard <dir>  (one self-contained html page)")
		return 2
	}
	files := sourceFiles(dir)
	churn, window := metrics.ProjectChurn(dir, files, months.since())
	ranked := metrics.Hotspots(dir, files, churn)
	fmt.Fprintln(os.Stderr, window.Note(ranked))
	g := graph.Build(files)
	page := dashboard.Page{
		Project: projectName(dir),
		Version: version,
		Files:   len(g.Files),
		Edges:   len(g.Edges),
	}
	for _, h := range ranked {
		page.Hotspots = append(page.Hotspots, dashboard.Item{
			Path:       rel(dir, h.File),
			Churn:      h.Churn,
			Complexity: h.Complexity,
			Score:      h.Score,
		})
	}
	doc := dashboard.Render(page)
	if *out != "" {
		if err := os.WriteFile(*out, []byte(doc), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	fmt.Print(doc)
	return 0
}

// projectName titles the page with the directory's own name rather than the
// path the caller typed, so `.` and `../thing` name the same project the same
// way.
func projectName(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return filepath.ToSlash(dir)
	}
	return filepath.Base(abs)
}

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "hotspots":
		os.Exit(hotspotsCmd(os.Args[2:]))
	case "analyze":
		os.Exit(analyzeCmd(os.Args[2:]))
	case "trace":
		os.Exit(traceCmd(os.Args[2:]))
	case "dead":
		os.Exit(deadCmd(os.Args[2:]))
	case "cycles":
		os.Exit(cyclesCmd(os.Args[2:]))
	case "god":
		os.Exit(godCmd(os.Args[2:]))
	case "report":
		os.Exit(reportCmd(os.Args[2:]))
	case "dashboard":
		os.Exit(dashboardCmd(os.Args[2:]))
	case "collect":
		os.Exit(collectCmd(os.Args[2:]))
	case "baseline":
		os.Exit(baselineCmd(os.Args[2:]))
	case "diff":
		os.Exit(diffCmd(os.Args[2:]))
	case "testgap":
		os.Exit(testgapCmd(os.Args[2:]))
	case "coverage":
		os.Exit(coverageCmd(os.Args[2:]))
	case "ownership":
		os.Exit(ownershipCmd(os.Args[2:]))
	case "coupling":
		os.Exit(couplingCmd(os.Args[2:]))
	case "risk":
		os.Exit(riskCmd(os.Args[2:]))
	case "tests":
		os.Exit(testsCmd(os.Args[2:]))
	case "hazards":
		os.Exit(hazardsCmd(os.Args[2:]))
	case "agents":
		os.Exit(agentsCmd(os.Args[2:]))
	case "badge":
		os.Exit(badgeCmd(os.Args[2:]))
	case "explain":
		os.Exit(explainCmd(os.Args[2:]))
	case "brief":
		os.Exit(briefCmd(os.Args[2:]))
	case "mcp":
		mcp.Serve(version, sourceFiles)
	case "help", "-h", "--help":
		usage(os.Stdout)
	case "version", "-version", "--version":
		fmt.Println("warpmap " + version)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", os.Args[1])
		usage(os.Stderr)
		os.Exit(2)
	}
}
