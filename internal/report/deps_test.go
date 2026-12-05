package report

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dfedoryshchev/warpmap/internal/deps"
	"github.com/dfedoryshchev/warpmap/internal/metrics"
	"github.com/dfedoryshchev/warpmap/internal/signal"
)

var (
	lodash   = deps.Component{Name: "lodash", Version: "4.17.20", Ecosystem: "npm", PURL: "pkg:npm/lodash@4.17.20"}
	requests = deps.Component{Name: "requests", Version: "2.25.0", Ecosystem: "pypi", PURL: "pkg:pypi/requests@2.25.0"}
)

func depSet() deps.Set {
	return deps.Set{Sources: []deps.Source{
		{File: "sbom.cdx.json", Format: deps.CycloneDX, Tool: "syft", Components: []deps.Component{
			lodash, requests, {Name: "left-pad", Version: "1.3.0", Ecosystem: "npm", PURL: "pkg:npm/left-pad@1.3.0"},
		}},
		{File: "sbom.spdx.json", Format: deps.SPDX, Tool: "syft", Components: []deps.Component{lodash}},
		{File: "grype.json", Format: deps.Grype, Tool: "grype", Advisories: []deps.Advisory{
			{ID: "GHSA-j8r2-6x86-q33q", Aliases: []string{"CVE-2023-32681"}, Severity: signal.Med, Package: requests, Fixed: []string{"2.31.0"}, Files: []string{"requirements.txt"}},
			{ID: "GHSA-29mw-wpgm-hmr9", Severity: signal.Med, Package: lodash, Fixed: []string{"4.17.21"}, Files: []string{"package-lock.json"}},
			{ID: "GHSA-35jh-r3h4-6jhm", Aliases: []string{"CVE-2021-23337"}, Severity: signal.High, Package: lodash, Fixed: []string{"4.17.21"}, Files: []string{"package-lock.json"}},
		}},
		{File: "osv.json", Format: deps.OSV, Tool: "osv-scanner", Advisories: []deps.Advisory{
			{ID: "CVE-2021-23337", Severity: signal.High, Package: lodash, Fixed: []string{"4.17.21"}, Files: []string{"web/package-lock.json"}},
		}},
	}}
}

const depHeading = "## dependencies\n"

// the section rolls the advisories up per package, the same advisory from two
// scanners counted once, and lists the inventory the bills hold.
func TestTheDependencySectionRollsAdvisoriesUpPerPackage(t *testing.T) {
	dir := auditProject(t)
	r := Build(dir, sources(t, dir), metrics.Churn{}, nil)
	set := depSet()
	r.Deps = &set

	md := r.Markdown()
	want := depHeading + "\n" +
		"Read from the files given with `--deps`; warpmap ran none of the tools that wrote them.\n\n" +
		"- inventory: 3 components (npm 2, pypi 1)\n" +
		"  - `sbom.cdx.json` - CycloneDX from syft, 3 components\n" +
		"  - `sbom.spdx.json` - SPDX from syft, 1 component\n" +
		"- vulnerable packages: 2, with 3 advisories (high 1, medium 2, low 0)\n" +
		"  - `grype.json` - Grype report from grype, 3 advisories\n" +
		"  - `osv.json` - OSV-Scanner report from osv-scanner, 1 advisory\n" +
		"- `lodash` 4.17.20 (npm) - high 1, medium 1 - GHSA-35jh-r3h4-6jhm, GHSA-29mw-wpgm-hmr9 - fixed in 4.17.21 - `package-lock.json`, `web/package-lock.json`\n" +
		"- `requests` 2.25.0 (pypi) - medium 1 - GHSA-j8r2-6x86-q33q - fixed in 2.31.0 - `requirements.txt`\n"
	if !strings.Contains(md, want) {
		t.Fatalf("the dependency section, want\n%s\nin\n%s", want, md)
	}
	if strings.Index(md, depHeading) < strings.Index(md, "## scope\n") || strings.Index(md, depHeading) > strings.Index(md, "## maturity") {
		t.Fatalf("the dependency section is not between the scope and the maturity section:\n%s", md)
	}

	raw, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Dependencies *struct {
			Sources []struct {
				File       string `json:"file"`
				Format     string `json:"format"`
				Tool       string `json:"tool"`
				Components int    `json:"components"`
				Advisories int    `json:"advisories"`
			} `json:"sources"`
			Components []deps.Component `json:"components"`
			Vulnerable []struct {
				Name       string `json:"name"`
				Version    string `json:"version"`
				Ecosystem  string `json:"ecosystem"`
				PURL       string `json:"purl"`
				High       int    `json:"high"`
				Medium     int    `json:"medium"`
				Low        int    `json:"low"`
				Advisories []struct {
					ID          string   `json:"id"`
					Aliases     []string `json:"aliases"`
					Severity    string   `json:"severity"`
					SourceTools []string `json:"source_tools"`
				} `json:"advisories"`
				FixedIn []string `json:"fixed_in"`
				Files   []string `json:"files"`
			} `json:"vulnerable"`
		} `json:"dependencies"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	d := p.Dependencies
	if d == nil || len(d.Sources) != 4 || d.Sources[0].Format != "cyclonedx" || d.Sources[0].Components != 3 || d.Sources[2].Advisories != 3 {
		t.Fatalf("the json sources read %+v", d)
	}
	if len(d.Components) != 3 || d.Components[0].Name != "left-pad" || d.Components[1].PURL != "pkg:npm/lodash@4.17.20" {
		t.Fatalf("the inventory is not every component once, in order: %+v", d.Components)
	}
	if len(d.Vulnerable) != 2 || d.Vulnerable[0].Name != "lodash" || d.Vulnerable[0].High != 1 || d.Vulnerable[0].Medium != 1 {
		t.Fatalf("the vulnerable packages read %+v", d.Vulnerable)
	}
	first := d.Vulnerable[0].Advisories[0]
	if first.ID != "GHSA-35jh-r3h4-6jhm" || len(first.Aliases) != 1 || first.Aliases[0] != "CVE-2021-23337" ||
		len(first.SourceTools) != 2 || first.SourceTools[0] != "grype" || first.SourceTools[1] != "osv-scanner" {
		t.Fatalf("the advisory two scanners reported reads %+v", first)
	}
}

func TestWithoutDependencyFilesTheReportHasNoSection(t *testing.T) {
	dir := auditProject(t)
	r := Build(dir, sources(t, dir), metrics.Churn{}, nil)
	if strings.Contains(r.Markdown(), depHeading) {
		t.Fatalf("the markdown grew a dependency section with nothing given:\n%s", r.Markdown())
	}
	raw, _ := r.JSON()
	if strings.Contains(string(raw), `"dependencies"`) {
		t.Fatalf("the json grew a dependencies key with nothing given:\n%s", raw)
	}

	r.Deps = &deps.Set{Sources: []deps.Source{{File: "grype.json", Format: deps.Grype, Tool: "grype"}}}
	md := r.Markdown()
	if !strings.Contains(md, "- inventory: no SBOM given\n") || !strings.Contains(md, "- vulnerable packages: none\n") {
		t.Fatalf("a scan with no SBOM and no matches should say both:\n%s", md)
	}
	r.Deps = &deps.Set{Sources: []deps.Source{{File: "sbom.json", Format: deps.CycloneDX, Tool: "syft"}}}
	if md := r.Markdown(); !strings.Contains(md, "- vulnerable packages: no vulnerability report given\n") {
		t.Fatalf("a bill alone should say no report was given:\n%s", md)
	}
}
