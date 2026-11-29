// Package workspace finds the packages of a JavaScript workspace monorepo: the
// directories the root package.json `workspaces` field or pnpm-workspace.yaml name
// by glob, each holding its own package.json.
package workspace

import (
	"bufio"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type Workspace struct {
	dir      string
	include  []string
	exclude  []string
	isPkgDir map[string]bool
}

// Load reads the workspace globs under dir. A project with neither manifest, or
// with a package.json that names no workspaces, is not a workspace: Found is false
// and Package names no package for any file.
func Load(dir string) Workspace {
	w := Workspace{dir: dir, isPkgDir: map[string]bool{}}
	for _, g := range append(packageJSONGlobs(dir), pnpmGlobs(dir)...) {
		g = strings.TrimPrefix(strings.TrimSuffix(g, "/"), "./")
		if neg, ok := strings.CutPrefix(g, "!"); ok {
			w.exclude = append(w.exclude, strings.TrimPrefix(neg, "./"))
		} else if g != "" {
			w.include = append(w.include, g)
		}
	}
	return w
}

func (w Workspace) Found() bool { return len(w.include) > 0 }

// Package returns the package that owns file, a path relative to the project with
// forward slashes: the deepest directory above it that a glob matches and that
// holds a package.json, or "" when it sits in none.
func (w Workspace) Package(file string) string {
	for d := path.Dir(file); d != "." && d != "/" && d != ""; d = path.Dir(d) {
		if w.isPackage(d) {
			return d
		}
	}
	return ""
}

func (w Workspace) isPackage(d string) bool {
	if is, seen := w.isPkgDir[d]; seen {
		return is
	}
	is := matchesAny(w.include, d) && !matchesAny(w.exclude, d)
	if is {
		_, err := os.Stat(filepath.Join(w.dir, filepath.FromSlash(d), "package.json"))
		is = err == nil
	}
	w.isPkgDir[d] = is
	return is
}

func matchesAny(globs []string, d string) bool {
	for _, g := range globs {
		if match(strings.Split(g, "/"), strings.Split(d, "/")) {
			return true
		}
	}
	return false
}

// match is path.Match per segment, plus `**` for any number of segments.
func match(pattern, name []string) bool {
	if len(pattern) == 0 {
		return len(name) == 0
	}
	if pattern[0] == "**" {
		for i := 0; i <= len(name); i++ {
			if match(pattern[1:], name[i:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	ok, err := path.Match(pattern[0], name[0])
	return ok && err == nil && match(pattern[1:], name[1:])
}

// packageJSONGlobs reads `workspaces` as npm and yarn write it: a list of globs,
// or yarn's object form with the list under `packages`.
func packageJSONGlobs(dir string) []string {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil
	}
	var manifest struct {
		Workspaces json.RawMessage `json:"workspaces"`
	}
	if json.Unmarshal(b, &manifest) != nil || manifest.Workspaces == nil {
		return nil
	}
	var list []string
	if json.Unmarshal(manifest.Workspaces, &list) == nil {
		return list
	}
	var obj struct {
		Packages []string `json:"packages"`
	}
	json.Unmarshal(manifest.Workspaces, &obj)
	return obj.Packages
}

// pnpmGlobs reads the `packages:` list of pnpm-workspace.yaml, the one block-list
// key pnpm uses for this, without a yaml parser.
func pnpmGlobs(dir string) []string {
	f, err := os.Open(filepath.Join(dir, "pnpm-workspace.yaml"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	in := false
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := s.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' && line[0] != '-' {
			in = strings.HasPrefix(trimmed, "packages:")
			continue
		}
		item, ok := strings.CutPrefix(trimmed, "-")
		if !in || !ok {
			continue
		}
		item = strings.TrimSpace(item)
		if q := item[:min(1, len(item))]; q == "'" || q == `"` {
			if end := strings.Index(item[1:], q); end >= 0 {
				item = item[1 : end+1]
			}
		} else if i := strings.Index(item, " #"); i >= 0 {
			item = strings.TrimSpace(item[:i])
		}
		out = append(out, item)
	}
	return out
}
