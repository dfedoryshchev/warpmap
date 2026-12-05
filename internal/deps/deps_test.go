package deps

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dfedoryshchev/warpmap/internal/signal"
)

func only(t *testing.T, s Set) Source {
	t.Helper()
	if len(s.Sources) != 1 || len(s.Unread) != 0 {
		t.Fatalf("want one source read, got %+v", s)
	}
	return s.Sources[0]
}

func names(cs []Component) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Ecosystem+":"+c.Name+"@"+c.Version)
	}
	return out
}

func TestACycloneDXBillListsItsComponentsAndNotItsSubject(t *testing.T) {
	src := only(t, Load(t.TempDir(), []string{filepath.Join("testdata", "syft.cdx.json")}))
	if src.File != "syft.cdx.json" || src.Format != CycloneDX || src.Tool != "syft" {
		t.Fatalf("source reads %q %q %q", src.File, src.Format, src.Tool)
	}
	want := []string{"npm:lodash@4.17.20", "npm:@babel/core@7.24.0", "pypi:requests@2.25.0", "pypi:urllib3@1.26.5"}
	if got := names(src.Components); !reflect.DeepEqual(got, want) {
		t.Fatalf("components %v, want %v (nested ones included, files and the subject left out)", got, want)
	}
	if src.Components[0].PURL != "pkg:npm/lodash@4.17.20" {
		t.Fatalf("the purl did not survive: %+v", src.Components[0])
	}
	if len(src.Advisories) != 0 {
		t.Fatalf("a bill carries no advisories: %+v", src.Advisories)
	}
}

func TestAnSPDXBillListsItsPackagesAndNotWhatItDescribes(t *testing.T) {
	src := only(t, Load(t.TempDir(), []string{filepath.Join("testdata", "syft.spdx.json")}))
	if src.Format != SPDX || src.Tool != "syft" {
		t.Fatalf("source reads %q %q", src.Format, src.Tool)
	}
	want := []string{"npm:lodash@4.17.20", "pypi:requests@2.25.0", "unknown:left-pad@1.3.0"}
	if got := names(src.Components); !reflect.DeepEqual(got, want) {
		t.Fatalf("components %v, want %v", got, want)
	}
}

func TestAGrypeReportIsOneAdvisoryPerMatch(t *testing.T) {
	src := only(t, Load(t.TempDir(), []string{filepath.Join("testdata", "grype.json")}))
	if src.Format != Grype || src.Tool != "grype" || len(src.Advisories) != 3 {
		t.Fatalf("source reads %q %q with %d advisories", src.Format, src.Tool, len(src.Advisories))
	}
	a := src.Advisories[0]
	want := Advisory{
		ID: "GHSA-35jh-r3h4-6jhm", Aliases: []string{"CVE-2021-23337"}, Severity: signal.High,
		Summary: "Command Injection in lodash",
		Package: Component{Name: "lodash", Version: "4.17.20", Ecosystem: "npm", PURL: "pkg:npm/lodash@4.17.20"},
		Fixed:   []string{"4.17.21"}, Files: []string{"package-lock.json"},
	}
	a.Raw = nil
	if !reflect.DeepEqual(a, want) {
		t.Fatalf("first advisory\n%+v\nwant\n%+v", a, want)
	}
	if src.Advisories[1].Severity != signal.Med || src.Advisories[2].Package.Ecosystem != "pypi" {
		t.Fatalf("severity or ecosystem mapped wrong: %+v", src.Advisories[1:])
	}
}

func TestAnOSVReportIsOneAdvisoryPerGroup(t *testing.T) {
	src := only(t, Load(t.TempDir(), []string{filepath.Join("testdata", "osv.json")}))
	if src.Format != OSV || src.Tool != "osv-scanner" || len(src.Advisories) != 2 {
		t.Fatalf("source reads %q %q with %d advisories", src.Format, src.Tool, len(src.Advisories))
	}
	lodash, requests := src.Advisories[0], src.Advisories[1]
	if lodash.ID != "GHSA-35jh-r3h4-6jhm" || !reflect.DeepEqual(lodash.Aliases, []string{"CVE-2021-23337"}) ||
		lodash.Severity != signal.High || !reflect.DeepEqual(lodash.Fixed, []string{"4.17.21"}) ||
		!reflect.DeepEqual(lodash.Files, []string{"package-lock.json"}) {
		t.Fatalf("the grouped advisory reads %+v", lodash)
	}
	if requests.Severity != signal.Med || requests.Package.Ecosystem != "pypi" ||
		!reflect.DeepEqual(requests.Fixed, []string{"2.31.0"}) || len(requests.Files) != 0 {
		t.Fatalf("the ungrouped advisory, from a lockfile outside the project, reads %+v", requests)
	}
}

func TestAnAbsolutePathInsideTheProjectReadsRelative(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.ToSlash(filepath.Join(dir, "web", "package-lock.json"))
	report := `{"results": [{"source": {"path": "` + lock + `"}, "packages": [{"package": {"name": "lodash", "version": "4.17.20", "ecosystem": "npm"},
		"vulnerabilities": [{"id": "GHSA-35jh-r3h4-6jhm"}]}]}]}`
	path := filepath.Join(t.TempDir(), "osv.json")
	if err := os.WriteFile(path, []byte(report), 0o644); err != nil {
		t.Fatal(err)
	}
	a := only(t, Load(dir, []string{path})).Advisories[0]
	if !reflect.DeepEqual(a.Files, []string{"web/package-lock.json"}) || a.Severity != signal.Med {
		t.Fatalf("advisory reads %+v; want web/package-lock.json, and an unrated advisory as medium", a)
	}
}

func TestAnAdvisoryIsAFindingOfItsTool(t *testing.T) {
	s := Load(t.TempDir(), []string{filepath.Join("testdata", "syft.cdx.json"), filepath.Join("testdata", "grype.json")})
	adapters := s.Adapters()
	if len(adapters) != 1 || adapters[0].Tool() != "grype" {
		t.Fatalf("want one source of findings, grype; got %d", len(adapters))
	}
	fs, err := adapters[0].Findings("")
	if err != nil || len(fs) != 3 {
		t.Fatalf("findings %d, err %v", len(fs), err)
	}
	f := fs[0]
	if f.RuleID != "GHSA-35jh-r3h4-6jhm" || f.Severity != signal.High ||
		f.Message != "lodash 4.17.20 (npm): Command Injection in lodash" || f.Recommendation != "fixed in 4.17.21" ||
		len(f.Locations) != 1 || f.Locations[0].File != "package-lock.json" || len(f.Raw) == 0 {
		t.Fatalf("finding reads %+v", f)
	}
}

func TestAFileThatIsNotReadIsNamed(t *testing.T) {
	for name, body := range map[string]string{
		"broken.json": `{"matches": [`,
		"sarif.json":  `{"version": "2.1.0", "runs": []}`,
		"bom.xml":     `<bom xmlns="http://cyclonedx.org/schema/bom/1.5"></bom>`,
	} {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		s := Load(t.TempDir(), []string{path})
		if len(s.Sources) != 0 || len(s.Unread) != 1 || s.Unread[0].Tool != "deps" || !strings.HasPrefix(s.Unread[0].Error, name+": ") {
			t.Fatalf("%s: want it named as unread, got %+v", name, s)
		}
		adapters := s.Adapters()
		if len(adapters) != 1 || adapters[0].Tool() != "deps" {
			t.Fatalf("%s: the unread file does not reach the report as a failing source", name)
		}
		if _, err := adapters[0].Findings(""); err == nil || err.Error() != s.Unread[0].Error {
			t.Fatalf("%s: the failing source says %v", name, err)
		}
	}
}

func TestSeverityByTool(t *testing.T) {
	for in, want := range map[string]signal.Severity{
		"Critical": signal.High, "High": signal.High, "Medium": signal.Med, "MODERATE": signal.Med,
		"Low": signal.Low, "Negligible": signal.Low, "Unknown": signal.Med, "": signal.Med,
		"9.8": signal.High, "7.0": signal.High, "6.9": signal.Med, "4.0": signal.Med, "3.1": signal.Low,
	} {
		if got := severity(in); got != want {
			t.Errorf("severity(%q) = %s, want %s", in, got, want)
		}
	}
}
