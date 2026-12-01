package sarif

import (
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/dfedoryshchev/warpmap/internal/signal"
)

func findings(t *testing.T, a signal.Adapter, dir string) []signal.Finding {
	t.Helper()
	fs, err := a.Findings(dir)
	if err != nil {
		t.Fatalf("%s: %v", a.Tool(), err)
	}
	return fs
}

func where(f signal.Finding) string {
	var at []string
	for _, l := range f.Locations {
		at = append(at, l.File+":"+strconv.Itoa(l.Line))
	}
	return strings.Join(at, ",")
}

func TestEachRunIsASourceNamedByItsTool(t *testing.T) {
	adapters := Load([]string{filepath.Join("testdata", "scan.sarif")})
	if len(adapters) != 2 || adapters[0].Tool() != "gitleaks" || adapters[1].Tool() != "semgrep" {
		var names []string
		for _, a := range adapters {
			names = append(names, a.Tool())
		}
		t.Fatalf("want one source per run, gitleaks then semgrep; got %v", names)
	}
	dir := t.TempDir()

	leak := findings(t, adapters[0], dir)
	if len(leak) != 1 {
		t.Fatalf("gitleaks: want 1 finding, got %+v", leak)
	}
	f := leak[0]
	if f.RuleID != "generic-api-key" || f.Severity != signal.Med || where(f) != "src/hub.ts:2" ||
		f.Message != "generic-api-key has detected secret for file src/hub.ts." {
		t.Fatalf("gitleaks finding mapped as %+v", f)
	}

	got := findings(t, adapters[1], dir)
	want := []struct {
		rule  string
		sev   signal.Severity
		where string
	}{
		{"js.no-eval", signal.High, "src/p.ts:1"},
		{"js.weak-hash", signal.Low, "src/my file.ts:3"},
		{"js.elsewhere", signal.Med, ""},
	}
	if len(got) != len(want) {
		t.Fatalf("semgrep: want %d findings (the pass result left out), got %+v", len(want), got)
	}
	for i, w := range want {
		if got[i].RuleID != w.rule || got[i].Severity != w.sev || where(got[i]) != w.where {
			t.Fatalf("semgrep finding %d: want %s [%s] at %q, got %s [%s] at %q", i, w.rule, w.sev, w.where, got[i].RuleID, got[i].Severity, where(got[i]))
		}
	}
}

// a secret scanner puts the matched text in the region's snippet, and the raw
// record is printed in the report, so the snippet must not travel with it.
func TestTheRawRecordLeavesTheSnippetOut(t *testing.T) {
	f := findings(t, Load([]string{filepath.Join("testdata", "scan.sarif")})[0], t.TempDir())[0]
	raw := string(f.Raw)
	if strings.Contains(raw, "placeholder") || strings.Contains(raw, "snippet") {
		t.Fatalf("the raw record carries the snippet: %s", raw)
	}
	if !strings.Contains(raw, `"startColumn":7`) || !strings.Contains(raw, `"ruleId":"generic-api-key"`) {
		t.Fatalf("the raw record lost what the tool said: %s", raw)
	}
}

func fileURI(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

func TestAbsoluteURIsAndBaseIDsLandRelativeToTheProject(t *testing.T) {
	dir := t.TempDir()
	log := `{"version": "2.1.0", "runs": [{
		"tool": {"driver": {"name": "trivy"}},
		"originalUriBaseIds": {"ROOT": {"uri": "` + fileURI(dir) + `/"}},
		"results": [
			{"ruleId": "a", "level": "warning", "message": {"text": "absolute"},
			 "locations": [{"physicalLocation": {"artifactLocation": {"uri": "` + fileURI(filepath.Join(dir, "src", "q.ts")) + `"}, "region": {"startLine": 4}}}]},
			{"ruleId": "b", "level": "none", "message": {"text": "by base id"},
			 "locations": [{"physicalLocation": {"artifactLocation": {"uri": "src/r.ts", "uriBaseId": "ROOT"}}}]}
		]}]}`
	path := filepath.Join(t.TempDir(), "trivy.sarif")
	if err := os.WriteFile(path, []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}
	got := findings(t, Load([]string{path})[0], dir)
	if len(got) != 2 || where(got[0]) != "src/q.ts:4" || where(got[1]) != "src/r.ts:0" || got[1].Severity != signal.Low {
		t.Fatalf("want src/q.ts:4 and src/r.ts (low), got %+v", got)
	}
}

func TestALogThatCannotBeReadIsNamedWithItsPath(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"broken.sarif": `{"version": "2.1.0", "runs": [`,
		"old.sarif":    `{"version": "2.0.0", "runs": []}`,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		adapters := Load([]string{path})
		if len(adapters) != 1 || adapters[0].Tool() != "sarif" {
			t.Fatalf("%s: want one sarif source that fails, got %d", name, len(adapters))
		}
		_, err := adapters[0].Findings(dir)
		if err == nil || !strings.Contains(err.Error(), path) {
			t.Fatalf("%s: the error does not name the file: %v", name, err)
		}
		if name == "old.sarif" && !strings.Contains(err.Error(), "2.1.0") {
			t.Fatalf("an older sarif version is not named as the reason: %v", err)
		}
	}
}
