package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type badgeDoc struct {
	SchemaVersion int    `json:"schemaVersion"`
	Label         string `json:"label"`
	Message       string `json:"message"`
	Color         string `json:"color"`
}

func runBadge(t *testing.T, args ...string) (badgeDoc, string) {
	t.Helper()
	out, code := captureStdout(t, func() int { return badgeCmd(args) })
	if code != 0 {
		t.Fatalf("exit %d, output\n%s", code, out)
	}
	var d badgeDoc
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("stdout is not one json object: %v\n%s", err, out)
	}
	return d, out
}

func TestBadgeColourFollowsTheUntestedShare(t *testing.T) {
	for _, c := range []struct {
		untested, of int
		color        string
	}{
		{0, 40, "brightgreen"},
		{4, 40, "green"},
		{5, 40, "yellow"},
		{10, 40, "yellow"},
		{11, 40, "orange"},
		{30, 40, "orange"},
		{31, 40, "red"},
		{40, 40, "red"},
	} {
		if got := badgeFor(c.untested, c.of).Color; got != c.color {
			t.Errorf("%d of %d untested: color %q, want %q", c.untested, c.of, got, c.color)
		}
	}
}

func TestBadgeIsAShieldsEndpointOverTheFixtureGraph(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"src/a.ts":      "export const a = 1\n",
		"src/b.ts":      "export const b = 2\n",
		"src/a.test.ts": "import { a } from './a'\nconsole.log(a)\n",
	})
	d, out := runBadge(t, dir)
	want := badgeDoc{1, "untested", "1 of 2 (50%)", "orange"}
	if d != want {
		t.Fatalf("got %+v, want %+v", d, want)
	}
	var keys map[string]any
	if err := json.Unmarshal([]byte(out), &keys); err != nil || len(keys) != 4 {
		t.Fatalf("want exactly the four endpoint keys, got %v (%v)", keys, err)
	}
}

func TestBadgeWritesTheSameJSONToAFile(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"src/a.ts": "export const a = 1\n"})
	_, out := runBadge(t, dir)
	target := filepath.Join(t.TempDir(), "badge.json")
	if stdout, code := captureStdout(t, func() int { return badgeCmd([]string{dir, "-o", target}) }); code != 0 || stdout != "" {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}
	b, err := os.ReadFile(target)
	if err != nil || string(b) != out {
		t.Fatalf("file %q (%v), want %q", b, err, out)
	}
}

func TestBadgeOnAProjectWithNoSourceFilesIsGreyNotGreen(t *testing.T) {
	d, _ := runBadge(t, t.TempDir())
	if d.Message != "no source files" || d.Color != "lightgrey" {
		t.Fatalf("got %+v", d)
	}
}
