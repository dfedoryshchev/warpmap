package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dfedoryshchev/warpmap/internal/metrics"
	"github.com/dfedoryshchev/warpmap/internal/signal"
)

type maturityPack struct {
	Findings []struct {
		SourceTool string `json:"source_tool"`
		RuleID     string `json:"rule_id"`
	} `json:"findings"`
	Maturity []struct {
		Kind     string `json:"kind"`
		Count    int    `json:"count"`
		Of       *int   `json:"of"`
		Measured string `json:"measured"`
		Items    []struct {
			ID     string   `json:"id"`
			Detail string   `json:"detail"`
			Files  []string `json:"files"`
		} `json:"items"`
	} `json:"maturity"`
}

// maturityProject is the audit project plus a test of the hub and a file that
// imports another only for its types.
func maturityProject(t *testing.T) string {
	t.Helper()
	dir := auditProject(t)
	for name, body := range map[string]string{
		"hub.test.ts": "import { hub } from \"./hub\";\nexport const checked = hub;\n",
		"types.ts":    "export type T = 1;\n",
		"shape.ts":    "import type { T } from \"./types\";\nexport const shape = 1;\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, "src", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// god modules, cycles and dead code describe how the code is kept, not what to
// act on first, so they are measured rows apart from the findings register,
// which keeps the lead signals and what other tools found.
func TestMaturityIsKeptApartFromTheFindings(t *testing.T) {
	dir := maturityProject(t)
	leak := tool{name: "gitleaks", fs: []signal.Finding{{RuleID: "generic-api-key", Severity: signal.High, Message: "Generic API Key",
		Locations: []signal.Location{{File: "src/hub.ts", Line: 2}}}}}
	r := Build(dir, sources(t, dir), metrics.Churn{}, nil, leak)

	raw, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var p maturityPack
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	if len(p.Findings) != 1 || p.Findings[0].SourceTool != "gitleaks" {
		t.Fatalf("the findings register holds more than the ingested finding: %+v", p.Findings)
	}

	var kinds []string
	for _, m := range p.Maturity {
		kinds = append(kinds, m.Kind)
	}
	if want := []string{"god-module", "cycle", "dead-code", "untested", "type-only-edges"}; !slices.Equal(kinds, want) {
		t.Fatalf("maturity rows are %v, want %v", kinds, want)
	}
	type row struct {
		count, of int
		files     []string
	}
	want := map[string]row{
		"god-module":      {1, -1, []string{"src/hub.ts"}},
		"cycle":           {1, -1, []string{"src/p.ts", "src/q.ts"}},
		"dead-code":       {21, -1, nil},
		"untested":        {24, 25, nil},
		"type-only-edges": {1, 24, []string{"src/shape.ts"}},
	}
	for _, m := range p.Maturity {
		w := want[m.Kind]
		if m.Count != w.count {
			t.Errorf("%s counts %d, want %d", m.Kind, m.Count, w.count)
		}
		switch {
		case w.of < 0 && m.Of != nil:
			t.Errorf("%s is a count and carries of=%d", m.Kind, *m.Of)
		case w.of >= 0 && (m.Of == nil || *m.Of != w.of):
			t.Errorf("%s is a share and carries of=%v, want %d", m.Kind, m.Of, w.of)
		}
		if m.Measured == "" {
			t.Errorf("%s does not say how it was measured", m.Kind)
		}
		var files []string
		for _, it := range m.Items {
			if !strings.HasPrefix(it.ID, "wm-"+m.Kind+"-") || len(it.ID) != len("wm-"+m.Kind+"-")+8 {
				t.Errorf("%s item has id %q", m.Kind, it.ID)
			}
			files = append(files, it.Files...)
		}
		slices.Sort(files)
		if w.files != nil && !slices.Equal(files, w.files) {
			t.Errorf("%s names %v, want %v", m.Kind, files, w.files)
		}
		if len(files) == 0 {
			t.Errorf("%s names no files", m.Kind)
		}
	}

	md := r.Markdown()
	at := strings.Index(md, "## maturity\n")
	if at < 0 {
		t.Fatalf("the markdown has no maturity section:\n%s", md)
	}
	if find := strings.Index(md, "## findings\n"); find < 0 || find > at {
		t.Fatalf("the maturity section is not apart from, and after, the findings:\n%s", md)
	}
	register := md[strings.Index(md, "## findings\n"):at]
	for _, kind := range []string{"god-module", "cycle", "dead-code"} {
		if strings.Contains(register, kind) {
			t.Fatalf("the findings register still carries %s:\n%s", kind, register)
		}
	}
	section := md[at:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	for _, line := range []string{
		"### god modules: 1\n",
		"### import cycles: 1\n",
		"### dead code: 21 files\n",
		"### untested: 24 of 25 source files (96%)\n",
		"### type-only edges: 1 of 24 (4%)\n",
	} {
		if !strings.Contains(section, line) {
			t.Fatalf("the maturity section lacks %q:\n%s", line, section)
		}
	}
	for _, m := range p.Maturity {
		for _, it := range m.Items {
			if !strings.Contains(section, "`"+it.ID+"`") || !strings.Contains(section, it.Detail) {
				t.Fatalf("the markdown does not carry %s %s:\n%s", it.ID, it.Detail, section)
			}
		}
	}
	if strings.Contains(section, "score") || strings.Contains(section, "**[") {
		t.Fatalf("the maturity section rates where it should measure:\n%s", section)
	}
}

// a project with nothing to measure keeps every row, at zero, so a reader sees
// the check ran and found nothing rather than a missing line.
func TestAnEmptyProjectMeasuresZero(t *testing.T) {
	r := Build(t.TempDir(), nil, metrics.Churn{}, nil)
	raw, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var p maturityPack
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Maturity) != 5 {
		t.Fatalf("want five rows at zero, got %+v", p.Maturity)
	}
	for _, m := range p.Maturity {
		if m.Count != 0 || m.Items == nil || len(m.Items) != 0 {
			t.Fatalf("%s on an empty project reads %+v", m.Kind, m)
		}
	}
	if !strings.Contains(string(raw), "\"maturity\": [") {
		t.Fatalf("no maturity list in\n%s", raw)
	}
}
