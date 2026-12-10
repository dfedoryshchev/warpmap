package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dfedoryshchev/warpmap/internal/config"
	"github.com/dfedoryshchev/warpmap/internal/coverage"
	"github.com/dfedoryshchev/warpmap/internal/covreport"
	"github.com/dfedoryshchev/warpmap/internal/gitcmd"
	"github.com/dfedoryshchev/warpmap/internal/graph"
	"github.com/dfedoryshchev/warpmap/internal/metrics"
	"github.com/dfedoryshchev/warpmap/internal/risk"
)

func coverageCmd(args []string) int {
	fset := flag.NewFlagSet("coverage", flag.ExitOnError)
	from := fset.String("from", "", "read this coverage report (lcov, istanbul json or cobertura xml) instead of looking for one")
	top := fset.Int("n", 15, "how many files to show; 0 shows all")
	asJSON := fset.Bool("json", false, "print the totals and every file as json")
	hot := fset.Bool("hot", false, "list the hotspots with lines that never ran, hottest first, instead of every file")
	wide := fset.Bool("wide", false, "list the files the most shipped files depend on with lines that never ran, instead of every file")
	run := fset.Bool("run", false, "run the project's coverage command first (coverage.command in warpmap.json, else one found in the project); this runs the project's code")
	timeout := fset.Duration("timeout", 30*time.Minute, "stop the coverage command after this long; 0 waits for it")
	months := monthsFlag(fset)
	dir := arg(parseArgs(fset, args), 0)
	if dir == "" {
		fmt.Fprintln(os.Stderr, "usage: warpmap coverage <dir> [--from <report> | --run [--timeout <d>]] [--hot] [--wide]")
		return 2
	}
	if *run && *from != "" {
		fmt.Fprintln(os.Stderr, "--run writes the report coverage reads; it cannot be given with --from")
		return 2
	}
	cfg := loadConfig(dir)
	if *run {
		if code := runCoverageCommand(dir, cfg, *timeout); code != 0 {
			return code
		}
	} else if *from == "" && cfg.Coverage.Command != "" && !reportPresent(dir) {
		fmt.Fprintf(os.Stderr, "coverage: %s sets coverage.command; --run would run it\n", config.FileName)
	}
	var r covreport.Report
	var err error
	path := *from
	if path != "" {
		if _, err := os.Stat(path); err != nil {
			fmt.Fprintf(os.Stderr, "--from %s: %v\n", path, err)
			return 2
		}
		r, err = covreport.Open(path, path)
	} else {
		r, err = covreport.Load(dir)
		path = filepath.Join(dir, filepath.FromSlash(r.Path))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if r.Path == "" {
		fmt.Fprintf(os.Stderr, "no coverage report at %s; testgap and risk read the import edge instead (structural)\n", covreport.Tried())
		return 1
	}
	files := sourceFiles(dir)
	in, outside := r.Join(dir, files)
	if len(in) == 0 {
		fmt.Fprintf(os.Stderr, "%s names %d files, none of them in the analysed tree\n", r.Path, len(r.Files))
		return 1
	}
	fmt.Fprintf(os.Stderr, "coverage: read from %s (%s)\n", r.Path, r.Format)
	warnIfStale(dir, path, r.Path, in)

	var rows []coverageRow
	var total covreport.Counts
	var unreported []string
	for _, f := range files {
		cf, ok := in[f]
		if !ok {
			if p := rel(dir, f); !coverage.IsTest(p) {
				unreported = append(unreported, p)
			}
			continue
		}
		c := cf.Counts()
		total = total.Add(c)
		ext := filepath.Ext(f)
		rows = append(rows, coverageRow{rel(dir, f), c, cf.Uncovered(), c.Lines == 0 && c.Functions == 0 && (ext == ".ts" || ext == ".tsx")})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if len(a.uncovered) != len(b.uncovered) {
			return len(a.uncovered) > len(b.uncovered)
		}
		if (a.counts.Lines == 0) != (b.counts.Lines == 0) {
			return b.counts.Lines == 0
		}
		return a.file < b.file
	})

	src := risk.Source{Ran: in}
	var hotRows []risk.Hot
	var wideRows []risk.Wide
	if *hot {
		ranked := rankedFiles(dir)
		churn, window := metrics.ProjectChurn(dir, ranked, months.since())
		hs, _ := rankHotspots(dir, ranked, churn)
		fmt.Fprintln(os.Stderr, window.Note(hs))
		hotRows = risk.HotUncovered(hs, src)
	}
	if *wide {
		wideRows = risk.WideUncovered(dir, graph.Build(files), src)
	}

	if *asJSON {
		type hits struct {
			Hit   int `json:"hit"`
			Found int `json:"found"`
		}
		type hotJSON struct {
			Rank       int      `json:"rank"`
			File       string   `json:"file"`
			Score      float64  `json:"score"`
			Churn      int      `json:"churn"`
			Complexity int      `json:"complexity"`
			Lines      hits     `json:"lines"`
			Uncovered  []string `json:"uncovered"`
		}
		type wideJSON struct {
			File      string   `json:"file"`
			Shipped   int      `json:"shipped"`
			Lines     hits     `json:"lines"`
			Uncovered []string `json:"uncovered"`
		}
		var hotOut *[]hotJSON
		if *hot {
			list := []hotJSON{}
			for _, h := range hotRows {
				list = append(list, hotJSON{h.Rank, rel(dir, h.File), h.Score, h.Churn, h.Complexity, hits{h.Counts.LinesHit, h.Counts.Lines}, covreport.Ranges(h.Uncovered)})
			}
			hotOut = &list
		}
		var wideOut *[]wideJSON
		if *wide {
			list := []wideJSON{}
			for _, w := range wideRows {
				list = append(list, wideJSON{rel(dir, w.File), w.Shipped, hits{w.Counts.LinesHit, w.Counts.Lines}, covreport.Ranges(w.Uncovered)})
			}
			wideOut = &list
		}
		type fileJSON struct {
			File      string   `json:"file"`
			Lines     hits     `json:"lines"`
			Functions hits     `json:"functions"`
			Uncovered []string `json:"uncovered"`
			TypesOnly bool     `json:"types_only,omitempty"`
		}
		out := []fileJSON{}
		for _, x := range rows {
			out = append(out, fileJSON{x.file, hits{x.counts.LinesHit, x.counts.Lines}, hits{x.counts.FunctionsHit, x.counts.Functions}, covreport.Ranges(x.uncovered), x.typesOnly})
		}
		if outside == nil {
			outside = []string{}
		}
		if unreported == nil {
			unreported = []string{}
		}
		writeJSON(os.Stdout, struct {
			From       string      `json:"from"`
			Format     string      `json:"format"`
			Lines      hits        `json:"lines"`
			Functions  hits        `json:"functions"`
			Files      []fileJSON  `json:"files"`
			Outside    []string    `json:"outside"`
			Unreported []string    `json:"unreported"`
			Hot        *[]hotJSON  `json:"hot,omitempty"`
			Wide       *[]wideJSON `json:"wide,omitempty"`
		}{filepath.ToSlash(r.Path), r.Format, hits{total.LinesHit, total.Lines}, hits{total.FunctionsHit, total.Functions}, out, outside, unreported, hotOut, wideOut})
		return 0
	}

	fmt.Printf("lines: %d of %d ran (%s)\n", total.LinesHit, total.Lines, covreport.Share(total.LinesHit, total.Lines))
	fmt.Printf("functions: %d of %d ran (%s)\n", total.FunctionsHit, total.Functions, covreport.Share(total.FunctionsHit, total.Functions))
	capped := func(n int) int {
		if *top <= 0 || *top > n {
			return n
		}
		return *top
	}
	more := func(shown, n int) {
		if shown < n {
			fmt.Printf("  ... and %d more (-n 0 shows all)\n", n-shown)
		}
	}
	if *hot {
		fmt.Println("hot files with lines that never ran, the hottest first:")
		if len(hotRows) == 0 {
			fmt.Println("  none")
		}
		limit := capped(len(hotRows))
		for _, h := range hotRows[:limit] {
			fmt.Printf("  #%-3d %.3f  churn=%-3d covered=%-6s %s  never ran: %s\n",
				h.Rank, h.Score, h.Churn, covreport.Share(h.Counts.LinesHit, h.Counts.Lines), rel(dir, h.File), strings.Join(covreport.Ranges(h.Uncovered), ", "))
		}
		more(limit, len(hotRows))
	}
	if *wide {
		fmt.Println("wide-reach files with lines that never ran, the most shipped dependents first:")
		if len(wideRows) == 0 {
			fmt.Println("  none")
		}
		limit := capped(len(wideRows))
		for _, w := range wideRows[:limit] {
			fmt.Printf("  shipped=%-3d covered=%-6s %s  never ran: %s\n",
				w.Shipped, covreport.Share(w.Counts.LinesHit, w.Counts.Lines), rel(dir, w.File), strings.Join(covreport.Ranges(w.Uncovered), ", "))
		}
		more(limit, len(wideRows))
	}
	if !*hot && !*wide {
		printCoverageRows(dir, rows, capped(len(rows)))
	}
	if len(outside) > 0 {
		fmt.Printf("%d %s outside the analysed files, not in the totals: %s\n",
			len(outside), plural(len(outside), "file in the report is", "files in the report are"), listed(outside))
	}
	if len(unreported) > 0 {
		fmt.Printf("%d analysed source %s not in the report, not in the totals: %s\n",
			len(unreported), plural(len(unreported), "file is", "files are"), listed(unreported))
	}
	return 0
}

type coverageRow struct {
	file      string
	counts    covreport.Counts
	uncovered []int
	typesOnly bool
}

func printCoverageRows(dir string, rows []coverageRow, limit int) {
	fmt.Printf("%d %s in the report, the most lines that never ran first:\n", len(rows), plural(len(rows), "file", "files"))
	for _, x := range rows[:limit] {
		switch {
		case x.typesOnly:
			fmt.Printf("  %s  (%s)\n", x.file, risk.TypesOnlyTag)
		case x.counts.Lines == 0:
			fmt.Printf("  %s  (no lines to run)\n", x.file)
		default:
			line := fmt.Sprintf("  covered=%-6s uncovered=%-4d %s", covreport.Share(x.counts.LinesHit, x.counts.Lines), len(x.uncovered), x.file)
			if len(x.uncovered) > 0 {
				line += "  never ran: " + strings.Join(covreport.Ranges(x.uncovered), ", ")
			}
			fmt.Println(line)
		}
	}
	if limit < len(rows) {
		fmt.Printf("  ... and %d more (-n 0 shows all)\n", len(rows)-limit)
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func listed(paths []string) string {
	const most = 10
	if len(paths) <= most {
		return strings.Join(paths, ", ")
	}
	return strings.Join(paths[:most], ", ") + fmt.Sprintf(" and %d more", len(paths)-most)
}

// warnIfStale says on stderr when the report was written before the latest
// commit to a file it covers. A report is not tracked, so its file time is
// the only clock it has.
func warnIfStale(dir, path, name string, in map[string]covreport.File) {
	fi, err := os.Stat(path)
	if err != nil {
		return
	}
	var paths strings.Builder
	paths.WriteString("--\n")
	for f := range in {
		paths.WriteString(rel(dir, f) + "\n")
	}
	cmd := gitcmd.Command(dir, "log", "-1", "--format=%ct", "--stdin", "HEAD")
	cmd.Stdin = strings.NewReader(paths.String())
	out, err := cmd.Output()
	if err != nil {
		return
	}
	secs, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return
	}
	last := time.Unix(secs, 0)
	if !fi.ModTime().Before(last) {
		return
	}
	const stamp = "2006-01-02 15:04 UTC"
	fmt.Fprintf(os.Stderr, "coverage: %s was written %s, before the latest commit to a file it covers (%s); its lines may not match the code, rerun the suite\n",
		name, fi.ModTime().UTC().Format(stamp), last.UTC().Format(stamp))
}
