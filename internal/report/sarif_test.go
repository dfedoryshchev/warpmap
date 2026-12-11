package report

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dfedoryshchev/warpmap/internal/metrics"
	"github.com/dfedoryshchev/warpmap/internal/signal"
)

type sarifLog struct {
	Version string `json:"version"`
	Runs    []struct {
		Tool struct {
			Driver struct {
				Name    string `json:"name"`
				Version string `json:"version"`
				Rules   []struct {
					ID string `json:"id"`
				} `json:"rules"`
			} `json:"driver"`
		} `json:"tool"`
		AutomationDetails struct {
			ID string `json:"id"`
		} `json:"automationDetails"`
		Results []struct {
			RuleID string `json:"ruleId"`
		} `json:"results"`
	} `json:"runs"`
}

func sarifOf(t *testing.T, r Report) (sarifLog, string) {
	t.Helper()
	raw, err := r.SARIF()
	if err != nil {
		t.Fatal(err)
	}
	var l sarifLog
	if err := json.Unmarshal(raw, &l); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	return l, string(raw)
}

// GitHub code scanning rejects a file holding two runs of one tool and
// category, so the export is one run of warpmap's own findings and an ingested
// finding never rides along, even one whose log names warpmap as its tool.
func TestSARIFIsOneRunOfWarpmapsOwnFindings(t *testing.T) {
	dir := auditProject(t)
	leak := tool{name: "gitleaks", fs: []signal.Finding{{
		RuleID:    "generic-api-key",
		Severity:  signal.High,
		Message:   "Generic API Key",
		Locations: []signal.Location{{File: "src/hub.ts", Line: 2}},
	}}}
	refed := tool{name: signal.Warpmap, fs: []signal.Finding{{
		ID:        "wm-cycle-ffffffff",
		RuleID:    "fed-back-rule",
		Message:   "a finding read back from an earlier export",
		Locations: []signal.Location{{File: "src/p.ts"}},
	}}}
	r := Build(dir, sources(t, dir), metrics.Churn{}, nil, leak, refed)
	r.Version = "9.9.9"

	l, raw := sarifOf(t, r)
	if l.Version != "2.1.0" {
		t.Fatalf("version %q, want 2.1.0", l.Version)
	}
	if len(l.Runs) != 1 {
		t.Fatalf("want exactly one run, got %d", len(l.Runs))
	}
	run := l.Runs[0]
	if run.Tool.Driver.Name != "warpmap" || run.Tool.Driver.Version != "9.9.9" {
		t.Fatalf("driver %+v, want warpmap 9.9.9", run.Tool.Driver)
	}
	if run.AutomationDetails.ID == "" {
		t.Fatal("automationDetails.id is empty, so the run has no category")
	}
	for _, ingested := range []string{"generic-api-key", "fed-back-rule"} {
		if strings.Contains(raw, ingested) {
			t.Fatalf("the export carries the ingested %q\n%s", ingested, raw)
		}
	}
	got := map[string]int{}
	for _, res := range run.Results {
		got[res.RuleID]++
	}
	if got["god-module"] != 1 || got["cycle"] != 1 || got["dead-code"] != 1 || got["untested"] != 1 {
		t.Fatalf("want one god-module, cycle, dead-code and untested result each, got %v", got)
	}
	if got["type-only-edges"] != 0 {
		t.Fatalf("a share of type-only edges is not a result: %v", got)
	}
}

func TestSARIFShape(t *testing.T) {
	r := Report{
		Version: "1.2.3",
		Maturity: []Measure{
			{Kind: "god-module", Measured: "fan in plus fan out", Items: []Finding{{
				ID: "wm-god-module-0a0b0c0d", SourceTool: signal.Warpmap, RuleID: "god-module",
				Message: "src/hub.ts (in=20 out=0)", Locations: []signal.Location{{File: "src/hub.ts"}},
			}}},
			{Kind: "cycle", Measured: "files that reach each other", Items: []Finding{}},
			{Kind: "dead-code", Measured: "files nothing imports", Items: []Finding{{
				ID: "wm-dead-code-11223344", SourceTool: signal.Warpmap, RuleID: "dead-code",
				Message:   "2 files nothing imports: src/a b.ts, src/c.ts",
				Locations: []signal.Location{{File: "src/a b.ts"}, {File: "src/c.ts", Line: 7}},
			}}},
			{Kind: "untested", Share: true, Measured: "no test imports", Items: []Finding{}},
			{Kind: "type-only-edges", Share: true, Measured: "type imports", Items: []Finding{{
				ID: "wm-type-only-edges-55667788", SourceTool: signal.Warpmap, RuleID: "type-only-edges",
				Message: "in 1 file: src/c.ts", Locations: []signal.Location{{File: "src/c.ts"}},
			}}},
		},
	}
	want := `{
  "$schema": "https://json.schemastore.org/sarif-2.1.0.json",
  "version": "2.1.0",
  "runs": [
    {
      "tool": {
        "driver": {
          "name": "warpmap",
          "version": "1.2.3",
          "informationUri": "https://github.com/dfedoryshchev/warpmap",
          "rules": [
            {
              "id": "god-module",
              "shortDescription": {
                "text": "God module"
              },
              "fullDescription": {
                "text": "Measured as fan in plus fan out."
              }
            },
            {
              "id": "cycle",
              "shortDescription": {
                "text": "Import cycle"
              },
              "fullDescription": {
                "text": "Measured as files that reach each other."
              }
            },
            {
              "id": "dead-code",
              "shortDescription": {
                "text": "Dead code"
              },
              "fullDescription": {
                "text": "Measured as files nothing imports."
              }
            },
            {
              "id": "untested",
              "shortDescription": {
                "text": "Untested source files"
              },
              "fullDescription": {
                "text": "Measured as no test imports."
              }
            }
          ]
        }
      },
      "automationDetails": {
        "id": "warpmap/"
      },
      "results": [
        {
          "ruleId": "god-module",
          "ruleIndex": 0,
          "level": "note",
          "message": {
            "text": "src/hub.ts (in=20 out=0)"
          },
          "locations": [
            {
              "physicalLocation": {
                "artifactLocation": {
                  "uri": "src/hub.ts"
                }
              }
            }
          ],
          "partialFingerprints": {
            "warpmapId/v1": "wm-god-module-0a0b0c0d"
          }
        },
        {
          "ruleId": "dead-code",
          "ruleIndex": 2,
          "level": "note",
          "message": {
            "text": "2 files nothing imports: src/a b.ts, src/c.ts"
          },
          "locations": [
            {
              "physicalLocation": {
                "artifactLocation": {
                  "uri": "src/a%20b.ts"
                }
              }
            },
            {
              "physicalLocation": {
                "artifactLocation": {
                  "uri": "src/c.ts"
                },
                "region": {
                  "startLine": 7
                }
              }
            }
          ],
          "partialFingerprints": {
            "warpmapId/v1": "wm-dead-code-11223344"
          }
        }
      ]
    }
  ]
}
`
	raw, err := r.SARIF()
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != want {
		t.Fatalf("got\n%s\nwant\n%s", raw, want)
	}
}

// a project with nothing to report still answers with lists, as the json does.
func TestSARIFOfANothingProjectHasEmptyResults(t *testing.T) {
	raw, err := Report{}.SARIF()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"results": []`) || strings.Contains(string(raw), "null") {
		t.Fatalf("an empty report does not print an empty results list:\n%s", raw)
	}
}
