package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/dfedoryshchev/warpmap/internal/metrics"
	"github.com/dfedoryshchev/warpmap/internal/signal"
)

type tool struct {
	name string
	fs   []signal.Finding
	err  error
}

func (a tool) Tool() string                              { return a.name }
func (a tool) Findings(string) ([]signal.Finding, error) { return a.fs, a.err }

type signalPack struct {
	Findings []struct {
		ID         string `json:"id"`
		SourceTool string `json:"source_tool"`
		RuleID     string `json:"rule_id"`
		Severity   string `json:"severity"`
		Message    string `json:"message"`
		Kind       string `json:"kind"`
		Detail     string `json:"detail"`
		Locations  []struct {
			File string `json:"file"`
			Line int    `json:"line"`
		} `json:"locations"`
		Files []string        `json:"files"`
		Raw   json.RawMessage `json:"raw"`
	} `json:"findings"`
	Limitations struct {
		Unread []struct {
			Tool  string `json:"tool"`
			Error string `json:"error"`
		} `json:"unread_sources"`
	} `json:"limitations"`
}

func packOf(t *testing.T, r Report) signalPack {
	t.Helper()
	raw, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var p signalPack
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	return p
}

// warpmap's own findings take the shape any other tool's will, so the report
// reads one list and not one per tool.
func TestOwnFindingsComeThroughTheSeam(t *testing.T) {
	dir := auditProject(t)
	p := packOf(t, Build(dir, sources(t, dir), metrics.Churn{}, nil))
	if len(p.Findings) < 3 {
		t.Fatalf("the fixture stopped producing findings: %+v", p.Findings)
	}
	for i, f := range p.Findings {
		if f.SourceTool != signal.Warpmap || f.RuleID == "" || f.RuleID != f.Kind || f.Message != f.Detail {
			t.Fatalf("finding %d is not in the shared shape: %+v", i, f)
		}
		if len(f.Locations) != len(f.Files) || len(f.Locations) == 0 {
			t.Fatalf("finding %d has %d locations for %d files", i, len(f.Locations), len(f.Files))
		}
		for j, l := range f.Locations {
			if l.File != f.Files[j] || l.Line != 0 {
				t.Fatalf("finding %d location %d is %+v, its file %s", i, j, l, f.Files[j])
			}
		}
	}
}

func TestAnIngestedFindingJoinsTheReport(t *testing.T) {
	dir := auditProject(t)
	leak := tool{name: "gitleaks", fs: []signal.Finding{{
		ID:        "wm-cycle-00000000",
		RuleID:    "generic-api-key",
		Severity:  signal.High,
		Message:   "Generic API Key",
		Locations: []signal.Location{{File: "src/hub.ts", Line: 2}},
		Raw:       json.RawMessage(`{"RuleID":"generic-api-key"}`),
	}}}
	own := Build(dir, sources(t, dir), metrics.Churn{}, nil)
	r := Build(dir, sources(t, dir), metrics.Churn{}, nil, leak)

	if len(r.Findings) != len(own.Findings)+1 {
		t.Fatalf("want warpmap's %d findings and the ingested one, got %d", len(own.Findings), len(r.Findings))
	}
	p := packOf(t, r)
	last := p.Findings[len(p.Findings)-1]
	if last.SourceTool != "gitleaks" || last.RuleID != "generic-api-key" || last.ID != "" {
		t.Fatalf("the ingested finding is not last, or carries a warpmap id: %+v", last)
	}
	if len(last.Locations) != 1 || last.Locations[0].File != "src/hub.ts" || last.Locations[0].Line != 2 {
		t.Fatalf("its location did not survive: %+v", last)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, last.Raw); err != nil || compact.String() != `{"RuleID":"generic-api-key"}` {
		t.Fatalf("its raw payload is %s", last.Raw)
	}

	md := r.Markdown()
	if !strings.Contains(md, "- **[high] gitleaks generic-api-key** - Generic API Key - `src/hub.ts:2`\n") {
		t.Fatalf("the markdown does not carry the ingested finding:\n%s", md)
	}
	if !strings.Contains(md, "- findings: "+itoa(len(r.Findings))+"\n") {
		t.Fatalf("the summary count leaves the ingested finding out:\n%s", md)
	}
}

func TestASourceThatCouldNotBeReadIsALimitation(t *testing.T) {
	dir := auditProject(t)
	broken := tool{name: "lcov", err: errors.New("coverage/lcov.info: line 4: no SF record")}
	r := Build(dir, sources(t, dir), metrics.Churn{}, nil, broken)

	if !strings.Contains(r.Markdown(), "- not read: lcov - coverage/lcov.info: line 4: no SF record\n") {
		t.Fatalf("the markdown limitations do not name the unread source:\n%s", r.Markdown())
	}
	if status, _ := r.Coverage(); status != "partial" {
		t.Fatalf("a source that could not be read leaves coverage %q", status)
	}
	p := packOf(t, r)
	if len(p.Limitations.Unread) != 1 || p.Limitations.Unread[0].Tool != "lcov" {
		t.Fatalf("the json limitations do not name the unread source: %+v", p.Limitations)
	}
	if clean := packOf(t, Build(dir, sources(t, dir), metrics.Churn{}, nil)); clean.Limitations.Unread == nil {
		t.Fatalf("with every source read, unread_sources should be an empty list, not missing")
	}
}

type hotPack struct {
	InHotspots *[]struct {
		File       string  `json:"file"`
		Line       int     `json:"line"`
		Hotspot    int     `json:"hotspot"`
		Score      float64 `json:"score"`
		SourceTool string  `json:"source_tool"`
		RuleID     string  `json:"rule_id"`
		Severity   string  `json:"severity"`
		Message    string  `json:"message"`
	} `json:"findings_in_hotspots"`
}

func hotOf(t *testing.T, r Report) hotPack {
	t.Helper()
	raw, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var p hotPack
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	return p
}

const hotHeading = "### scanner findings in the top hotspots\n"

// a scanner's finding inside a file the hotspot ranking already flags is the
// one to read first, so the report lifts it into the lead signals.
func TestAScannerFindingInAHotFileLeads(t *testing.T) {
	dir := auditProject(t)
	scan := tool{name: "gitleaks", fs: []signal.Finding{
		{RuleID: "generic-api-key", Severity: signal.Med, Message: "in a file no commit touched", Locations: []signal.Location{{File: "src/leaf03.ts", Line: 1}}},
		{RuleID: "generic-api-key", Severity: signal.Med, Message: "Generic API Key", Locations: []signal.Location{{File: "src/p.ts"}}},
		{RuleID: "generic-api-key", Severity: signal.High, Message: "Generic API Key", Locations: []signal.Location{{File: "src/hub.ts", Line: 2}}},
	}}
	coverage := tool{name: "lcov", fs: []signal.Finding{
		{RuleID: "never-ran", Severity: signal.Low, Message: "never ran", Locations: []signal.Location{{File: "src/hub.ts"}}},
	}}
	r := Build(dir, sources(t, dir), metrics.Churn{"src/hub.ts": 9, "src/p.ts": 4}, nil, coverage, scan)
	r.JoinHotspots([]string{"gitleaks"})

	md := r.Markdown()
	want := hotHeading + "\n" +
		"Findings read from SARIF that point into one of the top 10 hotspots, hottest file first.\n\n" +
		"- `src/hub.ts:2` - hotspot #1 (score 1.000) - **[high] gitleaks generic-api-key** - Generic API Key\n" +
		"- `src/p.ts` - hotspot #2 (score "
	if !strings.Contains(md, want) {
		t.Fatalf("the lead signals do not carry the joined findings, want\n%s\nin\n%s", want, md)
	}
	section := md[strings.Index(md, hotHeading):]
	section = section[:strings.Index(section, "\n## ")]
	if strings.Contains(section, "leaf03") || strings.Contains(section, "never-ran") {
		t.Fatalf("the section joins a cold file or a source it was not asked to:\n%s", section)
	}
	if strings.Index(md, hotHeading) > strings.Index(md, "## findings\n") {
		t.Fatalf("the joined findings are not in the lead signals:\n%s", md)
	}

	p := hotOf(t, r)
	if p.InHotspots == nil || len(*p.InHotspots) != 2 {
		t.Fatalf("the json does not carry the two joined findings: %+v", p.InHotspots)
	}
	first := (*p.InHotspots)[0]
	if first.File != "src/hub.ts" || first.Line != 2 || first.Hotspot != 1 || first.Score != 1 ||
		first.SourceTool != "gitleaks" || first.RuleID != "generic-api-key" || first.Severity != "high" || first.Message != "Generic API Key" {
		t.Fatalf("the first joined finding reads %+v", first)
	}
}

// with no scanner output given, the report is the one it was: no section, no
// key in the json.
func TestWithoutScannerOutputTheReportHasNoJoin(t *testing.T) {
	dir := auditProject(t)
	r := Build(dir, sources(t, dir), metrics.Churn{"src/hub.ts": 9}, nil)
	if strings.Contains(r.Markdown(), "scanner findings") {
		t.Fatalf("the markdown grew a section with nothing to join:\n%s", r.Markdown())
	}
	raw, _ := r.JSON()
	if strings.Contains(string(raw), "findings_in_hotspots") {
		t.Fatalf("the json grew a key with nothing to join:\n%s", raw)
	}

	r.JoinHotspots([]string{"semgrep"})
	if !strings.Contains(r.Markdown(), hotHeading+"\nFindings read from SARIF that point into one of the top 10 hotspots, hottest file first.\n\n- none\n") {
		t.Fatalf("a scanner with nothing in a hot file should read none:\n%s", r.Markdown())
	}
	if p := hotOf(t, r); p.InHotspots == nil || len(*p.InHotspots) != 0 {
		t.Fatalf("with scanner output given the json key is an empty list, got %+v", p.InHotspots)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
