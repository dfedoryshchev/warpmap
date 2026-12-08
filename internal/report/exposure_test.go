package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dfedoryshchev/warpmap/internal/metrics"
)

// a.ts is the hottest file and every line of it ran; b.ts is second and line 2
// never ran. core.ts has three shipped dependents and every line ran; dep.ts
// has two and line 1 never ran.
func exposureProject(t *testing.T, lcov bool) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"src/a.ts":      strings.Repeat("if (x) { y(); }\n", 20),
		"src/b.ts":      strings.Repeat("if (x) { y(); }\n", 10),
		"src/core.ts":   "export const core = 1;\n",
		"src/dep.ts":    "export const dep = 1;\nexport const two = 2;\n",
		"src/u1.ts":     "import { core } from \"./core\";\nimport { dep } from \"./dep\";\n",
		"src/u2.ts":     "import { core } from \"./core\";\nimport { dep } from \"./dep\";\n",
		"src/u3.ts":     "import { core } from \"./core\";\n",
		"src/a.test.ts": "import { a } from \"./a\";\nimport { core } from \"./core\";\n",
	}
	if lcov {
		files["coverage/lcov.info"] = "SF:src/a.ts\nDA:1,1\nDA:2,1\nend_of_record\n" +
			"SF:src/b.ts\nDA:1,1\nDA:2,0\nDA:3,1\nDA:4,1\nend_of_record\n" +
			"SF:src/core.ts\nDA:1,1\nend_of_record\n" +
			"SF:src/dep.ts\nDA:1,0\nDA:2,1\nend_of_record\n" +
			"SF:src/u1.ts\nDA:1,1\nend_of_record\n" +
			"SF:src/u2.ts\nDA:1,1\nend_of_record\n" +
			"SF:src/u3.ts\nDA:1,1\nend_of_record\n"
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

var exposureChurn = metrics.Churn{"src/a.ts": 9, "src/b.ts": 6, "src/u1.ts": 1, "src/u2.ts": 1, "src/u3.ts": 1}

// section is the markdown under heading, up to the next heading.
func section(t *testing.T, md, heading string) string {
	t.Helper()
	_, after, ok := strings.Cut(md, heading+"\n")
	if !ok {
		t.Fatalf("no %q in\n%s", heading, md)
	}
	if i := strings.Index(after, "\n#"); i >= 0 {
		after = after[:i]
	}
	return after
}

func TestReportListsTheHotspotsWithLinesNoTestRan(t *testing.T) {
	dir := exposureProject(t, true)
	md := Build(dir, sources(t, dir), exposureChurn, nil).Markdown()

	hot := section(t, md, "### hotspots with lines no test ran")
	if !strings.Contains(hot, "read from coverage/lcov.info") {
		t.Fatalf("the hot section does not name its source:\n%s", hot)
	}
	if !strings.Contains(hot, "` `src/b.ts` - hotspot #2 (score ") || !strings.Contains(hot, "churn 6) - 75.0% of 4 lines ran, never ran: 2\n") {
		t.Fatalf("the hot section does not list src/b.ts at #2 with its lines:\n%s", hot)
	}
	if !strings.Contains(hot, "- `wm-hot-uncovered-") {
		t.Fatalf("the hot item carries no id:\n%s", hot)
	}
	if strings.Contains(hot, "src/a.ts") {
		t.Fatalf("the hottest file ran every line and is listed:\n%s", hot)
	}

	wide := section(t, md, "### wide-reach files with lines no test ran")
	if !strings.Contains(wide, "` `src/dep.ts` - 2 shipped files depend on it - 50.0% of 2 lines ran, never ran: 1\n") {
		t.Fatalf("the wide section does not list src/dep.ts:\n%s", wide)
	}
	if strings.Contains(wide, "src/core.ts") {
		t.Fatalf("a wide file every line of which ran is listed:\n%s", wide)
	}
}

func TestReportFallsBackToTheImportEdgeWithNoCoverageReport(t *testing.T) {
	dir := exposureProject(t, false)
	md := Build(dir, sources(t, dir), exposureChurn, nil).Markdown()

	hot := section(t, md, "### hotspots with lines no test ran")
	if !strings.Contains(hot, "Structural: no coverage report was read") || strings.Contains(hot, "lines ran") {
		t.Fatalf("with no report the hot section does not say it reads the import edge, or mixes in line data:\n%s", hot)
	}
	if !strings.Contains(hot, "- `wm-hot-untested-") || !strings.Contains(hot, "`src/b.ts` - hotspot #2") || strings.Contains(hot, "src/a.ts") {
		t.Fatalf("the structural hot list should hold src/b.ts at #2 and not the tested src/a.ts:\n%s", hot)
	}
	wide := section(t, md, "### wide-reach files with lines no test ran")
	if !strings.Contains(wide, "`src/dep.ts` - 2 shipped files depend on it - no test imports it\n") || strings.Contains(wide, "src/core.ts") {
		t.Fatalf("the structural wide list should hold src/dep.ts and not the imported src/core.ts:\n%s", wide)
	}
}

func TestJSONCarriesTheExposureTheMarkdownStates(t *testing.T) {
	dir := exposureProject(t, true)
	r := Build(dir, sources(t, dir), exposureChurn, nil)
	raw, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Exposure struct {
			TestedBy string `json:"tested_by"`
			Hot      []struct {
				ID        string   `json:"id"`
				File      string   `json:"file"`
				Hotspot   int      `json:"hotspot"`
				Uncovered []string `json:"uncovered"`
			} `json:"hot"`
			Wide []struct {
				ID      string `json:"id"`
				File    string `json:"file"`
				Shipped int    `json:"shipped"`
			} `json:"wide"`
		} `json:"exposure"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	e := got.Exposure
	if e.TestedBy != "coverage/lcov.info" || len(e.Hot) != 1 || e.Hot[0].File != "src/b.ts" || e.Hot[0].Hotspot != 2 ||
		strings.Join(e.Hot[0].Uncovered, ",") != "2" || len(e.Wide) != 1 || e.Wide[0].File != "src/dep.ts" || e.Wide[0].Shipped != 2 {
		t.Fatalf("exposure in the pack %+v", e)
	}
	md := r.Markdown()
	for _, id := range []string{e.Hot[0].ID, e.Wide[0].ID} {
		if id == "" || !strings.Contains(md, "- `"+id+"` ") {
			t.Fatalf("id %q is not in the markdown", id)
		}
	}
}
