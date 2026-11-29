package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// monorepoProject is a two-package workspace with no git history, so every score
// is the complexity share: packages/big holds one file far more complex than
// anything in packages/small, which is what pushed small's files toward zero.
func monorepoProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"package.json":                 `{"name": "root", "private": true, "workspaces": ["packages/*"]}`,
		"packages/big/package.json":    `{"name": "big"}`,
		"packages/big/src/engine.ts":   strings.Repeat("if (x) { y(); }\n", 200),
		"packages/big/src/util.ts":     strings.Repeat("if (x) { y(); }\n", 20),
		"packages/small/package.json":  `{"name": "small"}`,
		"packages/small/src/parse.ts":  strings.Repeat("if (x) { y(); }\n", 8),
		"packages/small/src/format.ts": strings.Repeat("if (x) { y(); }\n", 2),
		"scripts/release.ts":           strings.Repeat("if (x) { y(); }\n", 4),
	})
	return dir
}

func TestHotspotsByPackageRanksEachWorkspacePackageOnItsOwnScale(t *testing.T) {
	dir := monorepoProject(t)
	out, code := captureStdout(t, func() int { return hotspotsCmd([]string{dir, "--by-package"}) })
	if code != 0 {
		t.Fatalf("hotspots --by-package exited %d", code)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var heads []string
	for _, l := range lines {
		if !strings.HasPrefix(l, " ") {
			heads = append(heads, strings.Fields(l)[0])
		}
	}
	if want := []string{"packages/big", "packages/small", "(outside"}; strings.Join(heads, ",") != strings.Join(want, ",") {
		t.Fatalf("package headings %q, want %q in order of each package's hottest file:\n%s", heads, want, out)
	}
	small := strings.Index(out, "packages/small")
	if !strings.Contains(out[small:], "1.000  churn=0   cx=") || !strings.Contains(out[small:], "packages/small/src/parse.ts") {
		t.Fatalf("packages/small's hottest file does not score 1.000 on its own scale:\n%s", out)
	}
	if !strings.Contains(out, "packages/small  2 files") {
		t.Fatalf("the package heading does not count its files:\n%s", out)
	}
}

func TestHotspotsByPackageCapsRowsPerPackage(t *testing.T) {
	dir := monorepoProject(t)
	out, code := captureStdout(t, func() int { return hotspotsCmd([]string{dir, "--by-package", "-n", "1"}) })
	if code != 0 {
		t.Fatalf("exited %d", code)
	}
	if strings.Contains(out, "util.ts") || strings.Contains(out, "format.ts") {
		t.Fatalf("-n 1 printed a package's second file:\n%s", out)
	}
}

func TestHotspotsByPackageJSON(t *testing.T) {
	dir := monorepoProject(t)
	out, code := captureStdout(t, func() int { return hotspotsCmd([]string{dir, "--by-package", "--json"}) })
	if code != 0 {
		t.Fatalf("exited %d", code)
	}
	var got struct {
		Measure  string `json:"measure"`
		Packages []struct {
			Package  string `json:"package"`
			Files    int    `json:"files"`
			Churn    int    `json:"churn"`
			Hotspots []struct {
				File  string  `json:"file"`
				Score float64 `json:"score"`
			} `json:"hotspots"`
		} `json:"packages"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not json: %v\n%s", err, out)
	}
	if len(got.Packages) != 3 || got.Packages[1].Package != "packages/small" || got.Packages[2].Package != "" {
		t.Fatalf("packages %+v, want big, small, then the files outside any package under \"\"", got.Packages)
	}
	if h := got.Packages[1].Hotspots; len(h) != 2 || h[0].File != "packages/small/src/parse.ts" || h[0].Score != 1 {
		t.Fatalf("small's ranking %+v, want parse.ts first at 1", h)
	}
}

// a project that is not a workspace prints exactly what plain hotspots prints, and
// stderr says why the flag changed nothing.
func TestHotspotsByPackageOnASinglePackageProjectIsThePlainRanking(t *testing.T) {
	dir := chainProject(t)
	writeFiles(t, dir, map[string]string{"package.json": `{"name": "single"}`})
	plain, code := captureStdout(t, func() int { return hotspotsCmd([]string{dir}) })
	if code != 0 {
		t.Fatalf("exited %d", code)
	}
	var stderr string
	by, code := captureStdout(t, func() int {
		var c int
		stderr = captureStderr(t, func() int { c = hotspotsCmd([]string{dir, "--by-package"}); return c })
		return c
	})
	if code != 0 {
		t.Fatalf("exited %d", code)
	}
	if by != plain {
		t.Fatalf("--by-package on a single package changed the output:\n%s\nwant\n%s", by, plain)
	}
	if !strings.Contains(stderr, "no workspace packages") {
		t.Fatalf("stderr does not say no workspace was found:\n%s", stderr)
	}
}
