// Package covreport reads the coverage report a project's own test run wrote:
// which lines and functions of each file ran under the suite. It reads
// reports, it never runs a suite.
package covreport

import (
	"bufio"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/signal"
)

// Function is one function the report instruments: where it starts and how
// many times it was called.
type Function struct {
	Name string
	Line int
	Hits int
}

// File is what the report says about one file. Path is as the report wrote
// it; Lines maps each instrumented line, 1-based, to how many times it ran.
type File struct {
	Path      string
	Lines     map[int]int
	Functions []Function
}

// Ran reports whether any line or function of the file ran under the suite.
func (f File) Ran() bool {
	for _, n := range f.Lines {
		if n > 0 {
			return true
		}
	}
	for _, fn := range f.Functions {
		if fn.Hits > 0 {
			return true
		}
	}
	return false
}

// Counts are a file's instrumented lines and functions, and how many of each
// ran.
type Counts struct {
	LinesHit, Lines, FunctionsHit, Functions int
}

// Add sums two counts.
func (c Counts) Add(o Counts) Counts {
	return Counts{c.LinesHit + o.LinesHit, c.Lines + o.Lines, c.FunctionsHit + o.FunctionsHit, c.Functions + o.Functions}
}

// Counts counts the file's lines and functions.
func (f File) Counts() Counts {
	var c Counts
	for _, n := range f.Lines {
		c.Lines++
		if n > 0 {
			c.LinesHit++
		}
	}
	for _, fn := range f.Functions {
		c.Functions++
		if fn.Hits > 0 {
			c.FunctionsHit++
		}
	}
	return c
}

// Uncovered returns the instrumented lines that never ran, in order.
func (f File) Uncovered() []int {
	var out []int
	for ln, n := range f.Lines {
		if n == 0 {
			out = append(out, ln)
		}
	}
	sort.Ints(out)
	return out
}

// Share is hit of found as a percentage, "-" when found is 0. It floors to a
// tenth of a percent, so a file with one line in a thousand never run does not
// read as 100.0%.
func Share(hit, found int) string {
	if found == 0 {
		return "-"
	}
	return strconv.FormatFloat(math.Floor(float64(hit)*1000/float64(found))/10, 'f', 1, 64) + "%"
}

// Ranges collapses sorted line numbers into runs: 12-18, 40.
func Ranges(lines []int) []string {
	out := []string{}
	for i := 0; i < len(lines); {
		j := i
		for j+1 < len(lines) && lines[j+1] == lines[j]+1 {
			j++
		}
		if j == i {
			out = append(out, strconv.Itoa(lines[i]))
		} else {
			out = append(out, fmt.Sprintf("%d-%d", lines[i], lines[j]))
		}
		i = j + 1
	}
	return out
}

// Report is a coverage report: its format (lcov, istanbul or cobertura), where
// it was read from and its files. Found in a project, Path is project-relative
// and slashed, and "" when the project has none.
type Report struct {
	Format string
	Path   string
	Files  []File
}

// Candidates are the places a report is looked for, project-relative, in
// order. It is read by path: the walk leaves coverage/ out, and a report is
// usually not tracked.
var Candidates = []string{"coverage/lcov.info", "lcov.info", "coverage/coverage-final.json", "coverage.xml", "cobertura.xml"}

// Tried names the candidates for a message: a, b or c.
func Tried() string {
	last := len(Candidates) - 1
	return strings.Join(Candidates[:last], ", ") + " or " + Candidates[last]
}

// ParseLCOV reads an lcov tracefile. TN, FNF, FNH, LF, LH, the branch records
// and anything unknown are optional and not needed: lines and functions are
// counted from DA, FN and FNDA. A file that appears in more than one record
// has its hits added up.
func ParseLCOV(r io.Reader) ([]File, error) {
	var files []*File
	index := map[string]*File{}
	var cur *File
	fnLine := map[string]int{}
	fnHits := map[string]int{}
	var fnOrder []string
	flush := func() {
		if cur == nil {
			return
		}
		for _, name := range fnOrder {
			addFunction(cur, Function{Name: name, Line: fnLine[name], Hits: fnHits[name]})
		}
		cur, fnLine, fnHits, fnOrder = nil, map[string]int{}, map[string]int{}, nil
	}
	seen := func(name string) {
		if _, ok := fnLine[name]; ok {
			return
		}
		if _, ok := fnHits[name]; ok {
			return
		}
		fnOrder = append(fnOrder, name)
	}

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if line == "end_of_record" {
			flush()
			continue
		}
		key, val, _ := strings.Cut(line, ":")
		bad := func() error { return fmt.Errorf("line %d: %s", n, line) }
		switch key {
		case "TN", "VER":
			continue
		case "SF":
			flush()
			f, ok := index[val]
			if !ok {
				f = &File{Path: val, Lines: map[int]int{}}
				index[val] = f
				files = append(files, f)
			}
			cur = f
			continue
		}
		if cur == nil {
			return nil, fmt.Errorf("line %d: %s with no SF record", n, key)
		}
		switch key {
		case "DA":
			parts := strings.Split(val, ",")
			if len(parts) < 2 {
				return nil, bad()
			}
			ln, err1 := strconv.Atoi(parts[0])
			hits, err2 := strconv.Atoi(parts[1])
			if err1 != nil || err2 != nil || ln < 1 {
				return nil, bad()
			}
			cur.Lines[ln] += hits
		case "FN":
			// lcov 2 writes FN:<start>,<end>,<name>; earlier versions FN:<start>,<name>.
			start, name, ok := strings.Cut(val, ",")
			ln, err := strconv.Atoi(start)
			if !ok || err != nil {
				return nil, bad()
			}
			if end, rest, ok := strings.Cut(name, ","); ok {
				if _, err := strconv.Atoi(end); err == nil {
					name = rest
				}
			}
			seen(name)
			fnLine[name] = ln
		case "FNDA":
			hitsText, name, ok := strings.Cut(val, ",")
			hits, err := strconv.Atoi(hitsText)
			if !ok || err != nil {
				return nil, bad()
			}
			seen(name)
			fnHits[name] += hits
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	flush()
	out := make([]File, len(files))
	for i, f := range files {
		out[i] = *f
	}
	return out, nil
}

func addFunction(f *File, fn Function) {
	for i, have := range f.Functions {
		if have.Name == fn.Name {
			f.Functions[i].Hits += fn.Hits
			if have.Line == 0 {
				f.Functions[i].Line = fn.Line
			}
			return
		}
	}
	f.Functions = append(f.Functions, fn)
}

type istanbulPos struct {
	Line int `json:"line"`
}

type istanbulRange struct {
	Start istanbulPos `json:"start"`
}

type istanbulFile struct {
	Path         *string                  `json:"path"`
	StatementMap map[string]istanbulRange `json:"statementMap"`
	S            map[string]int           `json:"s"`
	FnMap        map[string]struct {
		Name string        `json:"name"`
		Decl istanbulRange `json:"decl"`
		Loc  istanbulRange `json:"loc"`
		Line int           `json:"line"`
	} `json:"fnMap"`
	F map[string]int `json:"f"`
}

// byIndex orders istanbul's string keys "0", "1", ... "10" as numbers.
func byIndex[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, errA := strconv.Atoi(keys[i])
		b, errB := strconv.Atoi(keys[j])
		if errA != nil || errB != nil {
			return keys[i] < keys[j]
		}
		return a < b
	})
	return keys
}

// ParseIstanbul reads an istanbul coverage map, the coverage-final.json that
// nyc, jest, vitest and c8 write: one entry per file. A line's hits are those
// of the busiest statement starting on it, as istanbul's own lcov reporter
// counts them; a function sits on the line its name is declared.
func ParseIstanbul(r io.Reader) ([]File, error) {
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]File, 0, len(keys))
	for _, k := range keys {
		var in istanbulFile
		if err := json.Unmarshal(raw[k], &in); err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
		if in.StatementMap == nil {
			return nil, fmt.Errorf("%s: no statementMap", k)
		}
		f := File{Path: k, Lines: map[int]int{}}
		if in.Path != nil && *in.Path != "" {
			f.Path = *in.Path
		}
		for _, id := range byIndex(in.StatementMap) {
			ln := in.StatementMap[id].Start.Line
			if ln < 1 {
				continue
			}
			if n, ok := f.Lines[ln]; !ok || in.S[id] > n {
				f.Lines[ln] = in.S[id]
			}
		}
		for _, id := range byIndex(in.FnMap) {
			fn := in.FnMap[id]
			ln := fn.Decl.Start.Line
			if ln == 0 {
				ln = fn.Line
			}
			if ln == 0 {
				ln = fn.Loc.Start.Line
			}
			f.Functions = append(f.Functions, Function{Name: fn.Name, Line: ln, Hits: in.F[id]})
		}
		out = append(out, f)
	}
	return out, nil
}

type coberturaLine struct {
	Number int `xml:"number,attr"`
	Hits   int `xml:"hits,attr"`
}

type coberturaDoc struct {
	XMLName xml.Name
	Sources []string `xml:"sources>source"`
	Classes []struct {
		Filename string `xml:"filename,attr"`
		Methods  []struct {
			Name  string          `xml:"name,attr"`
			Hits  *int            `xml:"hits,attr"`
			Lines []coberturaLine `xml:"lines>line"`
		} `xml:"methods>method"`
		Lines []coberturaLine `xml:"lines>line"`
	} `xml:"packages>package>classes>class"`
}

// ParseCobertura reads a Cobertura XML report, which coverage.py, pytest-cov,
// istanbul and most .NET and Java tools write. A class's filename is taken
// against the first source directory that holds it, and as it stands when none
// does: a report written on another machine names that machine's checkout.
// Classes of one file are one file, their hits added.
func ParseCobertura(r io.Reader) ([]File, error) {
	var doc coberturaDoc
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, err
	}
	if doc.XMLName.Local != "coverage" {
		return nil, fmt.Errorf("<%s> is not a cobertura <coverage> document", doc.XMLName.Local)
	}
	var files []*File
	index := map[string]*File{}
	for _, c := range doc.Classes {
		path := sourced(c.Filename, doc.Sources)
		f, ok := index[path]
		if !ok {
			f = &File{Path: path, Lines: map[int]int{}}
			index[path] = f
			files = append(files, f)
		}
		for _, l := range c.Lines {
			if l.Number >= 1 {
				f.Lines[l.Number] += l.Hits
			}
		}
		for _, m := range c.Methods {
			fn := Function{Name: m.Name}
			if len(m.Lines) > 0 {
				fn.Line = m.Lines[0].Number
				fn.Hits = m.Lines[0].Hits
			}
			if m.Hits != nil {
				fn.Hits = *m.Hits
			}
			f.Functions = append(f.Functions, fn)
		}
	}
	out := make([]File, len(files))
	for i, f := range files {
		out[i] = *f
	}
	return out, nil
}

func sourced(name string, sources []string) string {
	if filepath.IsAbs(filepath.FromSlash(name)) {
		return name
	}
	for _, s := range sources {
		p := filepath.Join(filepath.FromSlash(strings.TrimSpace(s)), filepath.FromSlash(name))
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return name
}

// Open reads the report at path, telling lcov, istanbul json and cobertura xml
// apart by their content; name is what the Report and its errors call it.
func Open(path, name string) (Report, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Report{}, err
	}
	body := bytes.TrimLeft(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), " \t\r\n")
	var files []File
	format := "lcov"
	switch {
	case bytes.HasPrefix(body, []byte("{")):
		format = "istanbul"
		files, err = ParseIstanbul(bytes.NewReader(body))
	case bytes.HasPrefix(body, []byte("<")):
		format = "cobertura"
		files, err = ParseCobertura(bytes.NewReader(body))
	default:
		files, err = ParseLCOV(bytes.NewReader(body))
	}
	if err != nil {
		return Report{Format: format}, fmt.Errorf("%s: %w", name, err)
	}
	return Report{Format: format, Path: name, Files: files}, nil
}

// Load reads the first report found under dir. No report is not an error: it
// returns a Report with no Path.
func Load(dir string) (Report, error) {
	for _, c := range Candidates {
		p := filepath.Join(dir, filepath.FromSlash(c))
		if fi, err := os.Stat(p); err != nil || fi.IsDir() {
			continue
		}
		return Open(p, c)
	}
	return Report{}, nil
}

// Join maps the report's files onto the walked files, keyed as the walk spells
// them; two spellings of one file are merged. outside holds the report's other
// files, project-relative when they sit inside dir and as written when not,
// sorted.
func (r Report) Join(dir string, walkedFiles []string) (in map[string]File, outside []string) {
	absDir := absolute(dir)
	walked := map[string]string{}
	for _, f := range walkedFiles {
		walked[rel(absDir, absolute(f))] = f
	}
	in = map[string]File{}
	seen := map[string]bool{}
	for _, f := range r.Files {
		p := rel(absDir, f.Path)
		w, ok := walked[p]
		if !ok {
			if p == "" {
				p = f.Path
			}
			if !seen[p] {
				seen[p] = true
				outside = append(outside, p)
			}
			continue
		}
		have, ok := in[w]
		if !ok {
			lines := maps.Clone(f.Lines)
			if lines == nil {
				lines = map[int]int{}
			}
			in[w] = File{Path: f.Path, Lines: lines, Functions: slices.Clone(f.Functions)}
			continue
		}
		for ln, n := range f.Lines {
			have.Lines[ln] += n
		}
		for _, fn := range f.Functions {
			addFunction(&have, fn)
		}
		in[w] = have
	}
	sort.Strings(outside)
	return in, outside
}

// rel turns a path as a report wrote it into one relative to dir, slashed, or
// "" when it lies outside dir.
func rel(absDir, p string) string {
	p = filepath.FromSlash(p)
	if filepath.IsAbs(p) {
		r, err := filepath.Rel(absDir, p)
		if err != nil {
			return ""
		}
		p = r
	}
	p = filepath.ToSlash(filepath.Clean(p))
	if p == ".." || strings.HasPrefix(p, "../") {
		return ""
	}
	return p
}

func absolute(dir string) string {
	if a, err := filepath.Abs(dir); err == nil {
		return a
	}
	return dir
}

const structural = "tested: a test imports the file (structural; %s)"

// Tested is what counts as tested for the walked files: the files the coverage
// report at from says ran under the suite, keyed as the walk spells them. ran
// is nil, and from "", when there is no report to go on, and the caller falls
// back to the import edge. The note says which, for stderr.
func Tested(dir string, files []string) (ran map[string]bool, from, note string) {
	r, err := Load(dir)
	if err != nil {
		return nil, "", fmt.Sprintf(structural, err)
	}
	if r.Path == "" {
		return nil, "", fmt.Sprintf(structural, "no coverage report at "+Tried())
	}
	absDir := absolute(dir)
	walked := map[string]string{}
	for _, f := range files {
		walked[rel(absDir, absolute(f))] = f
	}
	ran = map[string]bool{}
	matched := 0
	for _, f := range r.Files {
		w, ok := walked[rel(absDir, f.Path)]
		if !ok {
			continue
		}
		matched++
		if f.Ran() {
			ran[w] = true
		}
	}
	if matched == 0 {
		return nil, "", fmt.Sprintf(structural, fmt.Sprintf("%s names %d files, none of them in the analysed tree", r.Path, len(r.Files)))
	}
	return ran, r.Path, "tested: a line ran under the suite, read from " + r.Path
}

// Adapter brings the report's files that ran no line at all into the report's
// findings.
// It is named for the format of the report it read.
type Adapter struct {
	format string
}

func (a *Adapter) Tool() string {
	if a.format == "" {
		return "coverage"
	}
	return a.format
}

func (a *Adapter) Findings(dir string) ([]signal.Finding, error) {
	r, err := Load(dir)
	a.format = r.Format
	if err != nil || r.Path == "" {
		return nil, err
	}
	absDir := absolute(dir)
	instrumented := 0
	var never []string
	for _, f := range r.Files {
		p := rel(absDir, f.Path)
		if p == "" || len(f.Lines) == 0 && len(f.Functions) == 0 {
			continue
		}
		instrumented++
		if !f.Ran() {
			never = append(never, p)
		}
	}
	if len(never) == 0 {
		return nil, nil
	}
	sort.Strings(never)
	locs := make([]signal.Location, len(never))
	for i, p := range never {
		locs[i] = signal.Location{File: p}
	}
	return []signal.Finding{{
		RuleID:         "never-ran",
		Severity:       signal.Low,
		Message:        fmt.Sprintf("%d of the %d files with lines to run ran none of them under the suite", len(never), instrumented),
		Recommendation: "add a test that runs them before you change them",
		Locations:      locs,
	}}, nil
}
