package covreport

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func parseFile(t *testing.T, name string) []File {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	files, err := ParseLCOV(f)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func byPath(files []File) map[string]File {
	out := map[string]File{}
	for _, f := range files {
		out[f.Path] = f
	}
	return out
}

func TestLCOVReadsLinesAndFunctionsPerFile(t *testing.T) {
	files := parseFile(t, "lcov.info")
	got := byPath(files)
	if len(files) != 4 {
		t.Fatalf("want 4 files, one per SF path, got %d: %+v", len(files), files)
	}
	a := got["src/a.ts"]
	if want := map[int]int{1: 3, 2: 3, 5: 0, 6: 0}; !reflect.DeepEqual(a.Lines, want) {
		t.Fatalf("src/a.ts lines %v, want %v", a.Lines, want)
	}
	if want := []Function{{"a", 1, 3}, {"helper", 5, 0}}; !reflect.DeepEqual(a.Functions, want) {
		t.Fatalf("src/a.ts functions %+v, want %+v", a.Functions, want)
	}
	if !a.Ran() {
		t.Fatalf("src/a.ts ran three lines and reads as not run")
	}
}

// one report can hold a file more than once, a record per test name; the hits
// add up.
func TestLCOVAddsUpAFileRecordedMoreThanOnce(t *testing.T) {
	b := byPath(parseFile(t, "lcov.info"))["src/b.ts"]
	if want := map[int]int{1: 0, 2: 4}; !reflect.DeepEqual(b.Lines, want) {
		t.Fatalf("src/b.ts lines %v, want %v", b.Lines, want)
	}
	if !b.Ran() {
		t.Fatalf("src/b.ts ran under the second test name and reads as not run")
	}
}

func TestLCOVToleratesMissingOptionalRecords(t *testing.T) {
	got := byPath(parseFile(t, "lcov.info"))
	d := got["src/d.ts"]
	if d.Ran() || len(d.Lines) != 1 || len(d.Functions) != 1 {
		t.Fatalf("src/d.ts, with no TN, LF or LH, read as %+v", d)
	}
	c, ok := got["./src/c.ts"]
	if !ok || !c.Ran() || c.Lines[1] != 1 {
		t.Fatalf("the last record, with no end_of_record, read as %+v (found %v)", c, ok)
	}
}

func TestLCOVReadsWindowsLineEndings(t *testing.T) {
	files, err := ParseLCOV(strings.NewReader("SF:src/a.ts\r\nDA:1,2\r\nend_of_record\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Path != "src/a.ts" || files[0].Lines[1] != 2 {
		t.Fatalf("got %+v", files)
	}
}

func TestLCOVNamesTheLineItCannotRead(t *testing.T) {
	for in, want := range map[string]string{
		"TN:x\nDA:1,1\n":                 "line 2: DA with no SF record",
		"SF:a.ts\nDA:one,1\n":            "line 2: DA:one,1",
		"SF:a.ts\nFNDA:x,f\n":            "line 2: FNDA:x,f",
		"SF:a.ts\nend_of_record\nLH:1\n": "line 3: LH with no SF record",
	} {
		_, err := ParseLCOV(strings.NewReader(in))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q gave error %v, want one naming %q", in, err, want)
		}
	}
}

func writeReport(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func walked(dir string, rel ...string) []string {
	out := make([]string, len(rel))
	for i, r := range rel {
		out[i] = filepath.Join(dir, filepath.FromSlash(r))
	}
	return out
}

// a runner writes absolute paths, or paths relative to where it ran, with or
// without a leading ./; all of them name the same walked file.
func TestTestedMapsEverySpellingOfAPathOntoTheWalk(t *testing.T) {
	dir := t.TempDir()
	abs := filepath.Join(dir, "src", "a.ts")
	writeReport(t, dir, "coverage/lcov.info",
		"SF:"+abs+"\nDA:1,1\nend_of_record\n"+
			"SF:./src/b.ts\nDA:1,2\nend_of_record\n"+
			"SF:src/c.ts\nDA:1,0\nend_of_record\n"+
			"SF:../elsewhere/x.ts\nDA:1,5\nend_of_record\n")
	files := walked(dir, "src/a.ts", "src/b.ts", "src/c.ts", "src/d.ts")
	ran, from, note := Tested(dir, files)
	want := map[string]bool{files[0]: true, files[1]: true}
	if !reflect.DeepEqual(ran, want) || from != "coverage/lcov.info" {
		t.Fatalf("ran %v from %q, want %v from coverage/lcov.info", ran, from, want)
	}
	if want := "tested: a line ran under the suite, read from coverage/lcov.info"; note != want {
		t.Fatalf("note %q, want %q", note, want)
	}
}

func TestTestedFallsBackToTheImportEdgeWithoutAReport(t *testing.T) {
	dir := t.TempDir()
	ran, from, note := Tested(dir, walked(dir, "src/a.ts"))
	if ran != nil || from != "" {
		t.Fatalf("no report, and ran is %v from %q", ran, from)
	}
	if want := "tested: a test imports the file (structural; no coverage report at coverage/lcov.info, lcov.info, coverage/coverage-final.json, coverage.xml or cobertura.xml)"; note != want {
		t.Fatalf("note %q, want %q", note, want)
	}
}

func TestTestedReadsAnIstanbulCoverageMap(t *testing.T) {
	dir := t.TempDir()
	a := filepath.ToSlash(filepath.Join(dir, "src", "a.ts"))
	c := filepath.ToSlash(filepath.Join(dir, "src", "c.ts"))
	writeReport(t, dir, "coverage/coverage-final.json", `{
  "`+a+`": {"path": "`+a+`",
    "statementMap": {"0": {"start": {"line": 1, "column": 0}, "end": {"line": 1, "column": 20}}},
    "fnMap": {}, "branchMap": {}, "s": {"0": 2}, "f": {}, "b": {}},
  "`+c+`": {"path": "`+c+`",
    "statementMap": {"0": {"start": {"line": 1, "column": 0}, "end": {"line": 1, "column": 20}}},
    "fnMap": {}, "branchMap": {}, "s": {"0": 0}, "f": {}, "b": {}}
}`)
	files := walked(dir, "src/a.ts", "src/c.ts")
	ran, from, _ := Tested(dir, files)
	if want := map[string]bool{files[0]: true}; !reflect.DeepEqual(ran, want) || from != "coverage/coverage-final.json" {
		t.Fatalf("ran %v from %q, want %v from coverage/coverage-final.json", ran, from, want)
	}
}

func TestTestedReadsCoberturaXML(t *testing.T) {
	for _, name := range []string{"coverage.xml", "cobertura.xml"} {
		dir := t.TempDir()
		writeReport(t, dir, "src/a.py", "a = 1\n")
		writeReport(t, dir, name, `<?xml version="1.0" ?>
<coverage version="7.6.1" timestamp="1796400000000" lines-valid="2" lines-covered="1" line-rate="0.5">
	<sources>
		<source>`+filepath.ToSlash(dir)+`</source>
	</sources>
	<packages>
		<package name="src" line-rate="0.5">
			<classes>
				<class name="a.py" filename="src/a.py" line-rate="1">
					<methods/>
					<lines><line number="1" hits="1"/></lines>
				</class>
				<class name="c.py" filename="src/c.py" line-rate="0">
					<methods/>
					<lines><line number="1" hits="0"/></lines>
				</class>
			</classes>
		</package>
	</packages>
</coverage>
`)
		files := walked(dir, "src/a.py", "src/c.py")
		ran, from, _ := Tested(dir, files)
		if want := map[string]bool{files[0]: true}; !reflect.DeepEqual(ran, want) || from != name {
			t.Fatalf("ran %v from %q, want %v from %s", ran, from, want, name)
		}
	}
}

// a report written on a CI runner names that runner's checkout as its source;
// its file names are still the project's own.
func TestTestedReadsCoberturaWrittenInAnotherCheckout(t *testing.T) {
	dir := t.TempDir()
	writeReport(t, dir, "coverage.xml", `<coverage><sources><source>/ci/checkout/app</source></sources>
<packages><package><classes><class filename="src/a.py"><lines><line number="1" hits="3"/></lines></class></classes></package></packages></coverage>`)
	files := walked(dir, "src/a.py")
	if ran, _, _ := Tested(dir, files); !ran[files[0]] {
		t.Fatalf("ran %v, want src/a.py read from another checkout's report", ran)
	}
}

func TestTestedFindsAReportAtTheProjectRoot(t *testing.T) {
	dir := t.TempDir()
	writeReport(t, dir, "lcov.info", "SF:src/a.ts\nDA:1,1\nend_of_record\n")
	files := walked(dir, "src/a.ts")
	if ran, from, note := Tested(dir, files); !ran[files[0]] || from != "lcov.info" || !strings.HasSuffix(note, "read from lcov.info") {
		t.Fatalf("ran %v from %q, note %q", ran, from, note)
	}
}

// a report whose paths name none of the walked files was written somewhere
// else, a CI runner's checkout or another package; reading it would call every
// file untested.
func TestTestedRefusesAReportThatNamesNoWalkedFile(t *testing.T) {
	dir := t.TempDir()
	writeReport(t, dir, "coverage/lcov.info",
		"SF:/ci/checkout/app/src/a.ts\nDA:1,1\nend_of_record\nSF:pkg/b.ts\nDA:1,1\nend_of_record\n")
	ran, _, note := Tested(dir, walked(dir, "src/a.ts"))
	if ran != nil {
		t.Fatalf("ran %v from a report about other files", ran)
	}
	if !strings.HasPrefix(note, "tested: a test imports the file (structural; ") ||
		!strings.Contains(note, "names 2 files, none of them in the analysed tree") {
		t.Fatalf("note %q", note)
	}
}

func TestTestedFallsBackOnAReportItCannotRead(t *testing.T) {
	dir := t.TempDir()
	writeReport(t, dir, "coverage/lcov.info", "DA:1,1\n")
	ran, _, note := Tested(dir, walked(dir, "src/a.ts"))
	if ran != nil || !strings.Contains(note, "structural; ") || !strings.Contains(note, "line 1: DA with no SF record") {
		t.Fatalf("ran %v, note %q", ran, note)
	}
}

// tinyProject writes the three-file project the testdata/tiny reports were
// taken from, with the reports' root rewritten to where it now lives.
func tinyProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range map[string]string{
		"src/a.ts":     "export function add(x: number, y: number) {\n  return x + y;\n}\nexport function sub(x: number, y: number) {\n  return x - y;\n}\nexport const twice = (x: number) => add(x, x);\n",
		"src/b.ts":     "export const b = 1;\nexport function unused() {\n  return b;\n}\n",
		"src/types.ts": "export type T = number;\n",
	} {
		writeReport(t, dir, name, src)
	}
	for _, name := range []string{"lcov.info", "coverage-final.json", "cobertura.xml"} {
		b, err := os.ReadFile(filepath.Join("testdata", "tiny", name))
		if err != nil {
			t.Fatal(err)
		}
		writeReport(t, dir, "reports/"+name, strings.ReplaceAll(string(b), "/build/tiny", filepath.ToSlash(dir)))
	}
	return dir
}

type tally struct {
	file string
	Counts
	uncovered string
}

func tallies(t *testing.T, dir, name string) (Counts, []tally) {
	t.Helper()
	r, err := Open(filepath.Join(dir, "reports", name), name)
	if err != nil {
		t.Fatal(err)
	}
	in, outside := r.Join(dir, walked(dir, "src/a.ts", "src/b.ts", "src/types.ts"))
	if len(outside) != 0 {
		t.Fatalf("%s: outside %v", name, outside)
	}
	var total Counts
	var out []tally
	for _, f := range walked(dir, "src/a.ts", "src/b.ts", "src/types.ts") {
		c := in[f].Counts()
		total = total.Add(c)
		out = append(out, tally{filepath.Base(f), c, strings.Join(Ranges(in[f].Uncovered()), ", ")})
	}
	return total, out
}

func TestOneRunReadsTheSameInAllThreeFormats(t *testing.T) {
	dir := tinyProject(t)
	wantTotal := Counts{LinesHit: 3, Lines: 5, FunctionsHit: 2, Functions: 4}
	wantFiles := []tally{
		{"a.ts", Counts{2, 3, 2, 3}, "5"},
		{"b.ts", Counts{1, 2, 0, 1}, "3"},
		{"types.ts", Counts{}, ""},
	}
	formats := map[string]string{"lcov.info": "lcov", "coverage-final.json": "istanbul", "cobertura.xml": "cobertura"}
	for name, format := range formats {
		if r, _ := Open(filepath.Join(dir, "reports", name), name); r.Format != format {
			t.Fatalf("%s read as %q, want %q", name, r.Format, format)
		}
		total, files := tallies(t, dir, name)
		if total != wantTotal || !reflect.DeepEqual(files, wantFiles) {
			t.Fatalf("%s: total %+v files %+v\nwant %+v %+v", name, total, files, wantTotal, wantFiles)
		}
	}
}

func TestAnAbsolutePathReportAndARelativeOneAgree(t *testing.T) {
	dir := t.TempDir()
	files := walked(dir, "src/a.ts", "src/b.ts")
	abs := "SF:" + files[0] + "\nDA:1,1\nDA:2,0\nDA:3,0\nend_of_record\nSF:" + files[1] + "\nDA:1,0\nend_of_record\n"
	relative := "SF:./src/a.ts\nDA:1,1\nDA:2,0\nDA:3,0\nend_of_record\nSF:src/b.ts\nDA:1,0\nend_of_record\n"
	var got []map[string]File
	for i, body := range []string{abs, relative} {
		name := []string{"abs.info", "rel.info"}[i]
		writeReport(t, dir, name, body)
		r, err := Open(filepath.Join(dir, name), name)
		if err != nil {
			t.Fatal(err)
		}
		in, outside := r.Join(dir, files)
		if len(in) != 2 || len(outside) != 0 {
			t.Fatalf("%s joined %d files, outside %v", name, len(in), outside)
		}
		got = append(got, in)
	}
	for _, f := range files {
		a, b := got[0][f], got[1][f]
		if a.Counts() != b.Counts() || !reflect.DeepEqual(a.Uncovered(), b.Uncovered()) {
			t.Fatalf("%s: absolute %+v, relative %+v", f, a, b)
		}
	}
	if r := Ranges(got[0][files[0]].Uncovered()); !reflect.DeepEqual(r, []string{"2-3"}) {
		t.Fatalf("uncovered %v, want [2-3]", r)
	}
}

// one walked file spelled two ways in a report is one file, its hits added.
func TestJoinMergesTwoSpellingsOfOneFileAndKeepsTheRestApart(t *testing.T) {
	dir := t.TempDir()
	files := walked(dir, "src/a.ts")
	writeReport(t, dir, "r.info", "SF:"+files[0]+"\nDA:1,1\nDA:2,0\nend_of_record\n"+
		"SF:./src/a.ts\nDA:2,3\nend_of_record\n"+
		"SF:../other/x.ts\nDA:1,1\nend_of_record\n"+
		"SF:src/App.vue\nDA:1,0\nend_of_record\n")
	r, err := Open(filepath.Join(dir, "r.info"), "r.info")
	if err != nil {
		t.Fatal(err)
	}
	in, outside := r.Join(dir, files)
	if c := in[files[0]].Counts(); c != (Counts{LinesHit: 2, Lines: 2}) {
		t.Fatalf("src/a.ts counts %+v", c)
	}
	if want := []string{"../other/x.ts", "src/App.vue"}; !reflect.DeepEqual(outside, want) {
		t.Fatalf("outside %v, want %v", outside, want)
	}
}

func TestRangesCollapseConsecutiveLines(t *testing.T) {
	if got := Ranges([]int{12, 13, 14, 15, 16, 17, 18, 40, 42, 43}); !reflect.DeepEqual(got, []string{"12-18", "40", "42-43"}) {
		t.Fatalf("got %v", got)
	}
	if got := Ranges(nil); got == nil || len(got) != 0 {
		t.Fatalf("no lines gave %#v, want an empty list", got)
	}
}

// istanbul counts statements; two on one line, one run and one not, leave the
// line run, as its own lcov reporter writes it.
func TestIstanbulLineHitsAreTheBusiestStatementOnTheLine(t *testing.T) {
	files, err := ParseIstanbul(strings.NewReader(`{"a.ts": {"path": "a.ts",
		"statementMap": {"0": {"start": {"line": 3}}, "1": {"start": {"line": 3}}, "2": {"start": {"line": 4}}},
		"s": {"0": 0, "1": 5, "2": 0}, "fnMap": {"0": {"name": "f", "decl": {"start": {"line": 2}}, "loc": {"start": {"line": 2}}}}, "f": {"0": 1}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := map[int]int{3: 5, 4: 0}; len(files) != 1 || !reflect.DeepEqual(files[0].Lines, want) {
		t.Fatalf("got %+v, want lines %v", files, want)
	}
	if want := []Function{{"f", 2, 1}}; !reflect.DeepEqual(files[0].Functions, want) {
		t.Fatalf("functions %+v, want %+v", files[0].Functions, want)
	}
}

func TestIstanbulNamesAJSONThatIsNotACoverageMap(t *testing.T) {
	_, err := ParseIstanbul(strings.NewReader(`{"total": {"lines": {"total": 5, "covered": 3, "pct": 60}}}`))
	if err == nil || !strings.Contains(err.Error(), "total: no statementMap") {
		t.Fatalf("a coverage summary gave %v", err)
	}
}

// coverage.py writes no methods, and a method without a hits attribute is
// counted from its first line.
func TestCoberturaReadsMethodsWithAndWithoutHits(t *testing.T) {
	files, err := ParseCobertura(strings.NewReader(`<coverage><packages><package><classes>
<class filename="a.ts"><methods>
<method name="f" hits="2"><lines><line number="1" hits="2"/></lines></method>
<method name="g"><lines><line number="5" hits="0"/><line number="6" hits="0"/></lines></method>
</methods><lines><line number="2" hits="2"/><line number="6" hits="0"/></lines></class>
</classes></package></packages></coverage>`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []Function{{"f", 1, 2}, {"g", 5, 0}}; len(files) != 1 || !reflect.DeepEqual(files[0].Functions, want) {
		t.Fatalf("got %+v, want functions %+v", files, want)
	}
	if _, err := ParseCobertura(strings.NewReader(`<report><x/></report>`)); err == nil || !strings.Contains(err.Error(), "<report>") {
		t.Fatalf("a document that is not cobertura gave %v", err)
	}
}

func TestAdapterIsQuietWhenThereIsNoReport(t *testing.T) {
	fs, err := (&Adapter{}).Findings(t.TempDir())
	if fs != nil || err != nil {
		t.Fatalf("no report gave %+v, %v", fs, err)
	}
}

func TestAdapterIsNamedForTheFormatItRead(t *testing.T) {
	dir := t.TempDir()
	writeReport(t, dir, "cobertura.xml", `<coverage><packages><package><classes><class filename="src/z.py"><lines><line number="1" hits="0"/></lines></class></classes></package></packages></coverage>`)
	a := &Adapter{}
	fs, err := a.Findings(dir)
	if err != nil || len(fs) != 1 || a.Tool() != "cobertura" {
		t.Fatalf("findings %+v, %v, tool %q", fs, err, a.Tool())
	}
}

func TestAdapterNamesTheFilesNoLineOfWhichRan(t *testing.T) {
	dir := t.TempDir()
	writeReport(t, dir, "coverage/lcov.info",
		"SF:"+filepath.Join(dir, "src", "z.ts")+"\nDA:1,0\nend_of_record\n"+
			"SF:src/a.ts\nDA:1,1\nend_of_record\n"+
			"SF:./src/m.ts\nFN:1,m\nFNDA:0,m\nDA:1,0\nDA:2,0\nend_of_record\n"+
			"SF:src/types.ts\nend_of_record\n")
	fs, err := (&Adapter{}).Findings(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 1 {
		t.Fatalf("want one finding, got %+v", fs)
	}
	f := fs[0]
	if f.RuleID != "never-ran" || f.Severity != "low" {
		t.Fatalf("rule %q severity %q", f.RuleID, f.Severity)
	}
	if want := "2 of the 3 files with lines to run ran none of them under the suite"; f.Message != want {
		t.Fatalf("message %q, want %q", f.Message, want)
	}
	var at []string
	for _, l := range f.Locations {
		at = append(at, l.File)
	}
	if strings.Join(at, " ") != "src/m.ts src/z.ts" {
		t.Fatalf("locations %v, want src/m.ts src/z.ts", at)
	}
}

func TestAdapterHasNothingToSayWhenEveryFileRan(t *testing.T) {
	dir := t.TempDir()
	writeReport(t, dir, "coverage/lcov.info", "SF:src/a.ts\nDA:1,1\nend_of_record\n")
	if fs, err := (&Adapter{}).Findings(dir); fs != nil || err != nil {
		t.Fatalf("got %+v, %v", fs, err)
	}
}

func TestAdapterNamesTheReportItCannotRead(t *testing.T) {
	dir := t.TempDir()
	writeReport(t, dir, "coverage/lcov.info", "TN:x\nDA:1,1\n")
	_, err := (&Adapter{}).Findings(dir)
	if err == nil || err.Error() != "coverage/lcov.info: line 2: DA with no SF record" {
		t.Fatalf("error %v", err)
	}
}
