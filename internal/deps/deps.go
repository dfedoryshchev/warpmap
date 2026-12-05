// Package deps reads what dependency tools wrote about a project: a software
// bill of materials (CycloneDX or SPDX JSON), which lists the packages it
// ships, and a vulnerability report (Grype or OSV-Scanner JSON), which lists
// the advisories against them. It runs none of those tools.
package deps

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/signal"
)

const (
	CycloneDX = "cyclonedx"
	SPDX      = "spdx"
	Grype     = "grype"
	OSV       = "osv-scanner"
)

// Component is one package a bill lists. Ecosystem is the purl type, or the
// scanner's own name for it lowercased, "unknown" when neither is there.
type Component struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Ecosystem string `json:"ecosystem"`
	PURL      string `json:"purl,omitempty"`
}

// Advisory is one vulnerability against one package, as one scanner reported
// it. Files are the manifests or lockfiles it was found through, project
// relative; one outside the project is left out.
type Advisory struct {
	ID       string
	Aliases  []string
	Severity signal.Severity
	Summary  string
	Package  Component
	Fixed    []string
	Files    []string
	Raw      json.RawMessage
}

// Source is one file read: a bill holds components, a report advisories.
// File is its base name, so no path off the auditing machine reaches the report.
type Source struct {
	File       string
	Format     string
	Tool       string
	Components []Component
	Advisories []Advisory
}

type Set struct {
	Sources []Source
	Unread  []signal.Unread
}

// Load reads each file and tells its format from its content.
func Load(dir string, paths []string) Set {
	absDir := dir
	if a, err := filepath.Abs(dir); err == nil {
		absDir = a
	}
	var s Set
	for _, p := range paths {
		src, err := read(absDir, p)
		if err != nil {
			s.Unread = append(s.Unread, signal.Unread{Tool: "deps", Error: filepath.Base(p) + ": " + err.Error()})
			continue
		}
		src.File = filepath.Base(p)
		s.Sources = append(s.Sources, src)
	}
	return s
}

// Adapters are the sources of findings among the files: one per report, named
// by its tool, and one failing source per file that could not be read.
func (s Set) Adapters() []signal.Adapter {
	var out []signal.Adapter
	for _, src := range s.Sources {
		if src.Format == Grype || src.Format == OSV {
			out = append(out, report{src})
		}
	}
	for _, u := range s.Unread {
		out = append(out, failed{errors.New(u.Error)})
	}
	return out
}

type failed struct{ err error }

func (failed) Tool() string { return "deps" }

func (f failed) Findings(string) ([]signal.Finding, error) { return nil, f.err }

type report struct{ src Source }

func (r report) Tool() string { return r.src.Tool }

func (r report) Findings(string) ([]signal.Finding, error) {
	out := make([]signal.Finding, 0, len(r.src.Advisories))
	for _, a := range r.src.Advisories {
		p := a.Package
		msg := fmt.Sprintf("%s %s (%s)", p.Name, p.Version, p.Ecosystem)
		if a.Summary != "" {
			msg += ": " + a.Summary
		}
		f := signal.Finding{RuleID: a.ID, Severity: a.Severity, Message: msg, Locations: []signal.Location{}, Raw: a.Raw}
		if len(a.Fixed) > 0 {
			f.Recommendation = "fixed in " + strings.Join(a.Fixed, ", ")
		}
		for _, file := range a.Files {
			f.Locations = append(f.Locations, signal.Location{File: file})
		}
		out = append(out, f)
	}
	return out, nil
}

func read(absDir, path string) (Source, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Source{}, err
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		return Source{}, fmt.Errorf("not JSON, the only form read: %w", err)
	}
	var bomFormat string
	json.Unmarshal(top["bomFormat"], &bomFormat)
	switch {
	case bomFormat == "CycloneDX":
		return cyclonedx(b)
	case top["spdxVersion"] != nil:
		return spdx(b)
	case top["matches"] != nil:
		return grype(absDir, b)
	case top["results"] != nil:
		return osv(absDir, b)
	}
	return Source{}, errors.New("not a CycloneDX or SPDX bill, nor a Grype or OSV-Scanner report")
}

// ecosystem is the type of a purl, pkg:<type>/<name>, else the fallback.
func ecosystem(purl, fallback string) string {
	if rest, ok := strings.CutPrefix(purl, "pkg:"); ok {
		if t, _, ok := strings.Cut(rest, "/"); ok && t != "" {
			return strings.ToLower(t)
		}
	}
	if fallback == "" {
		return "unknown"
	}
	return strings.ToLower(fallback)
}

type cdxComponent struct {
	Type       string         `json:"type"`
	Group      string         `json:"group"`
	Name       string         `json:"name"`
	Version    string         `json:"version"`
	PURL       string         `json:"purl"`
	Components []cdxComponent `json:"components"`
}

func cyclonedx(b []byte) (Source, error) {
	var bom struct {
		Metadata struct {
			Tools json.RawMessage `json:"tools"`
		} `json:"metadata"`
		Components []cdxComponent `json:"components"`
	}
	if err := json.Unmarshal(b, &bom); err != nil {
		return Source{}, err
	}
	src := Source{Format: CycloneDX, Tool: cdxTool(bom.Metadata.Tools), Components: []Component{}}
	var walk func([]cdxComponent)
	walk = func(cs []cdxComponent) {
		for _, c := range cs {
			if c.Type != "file" {
				name := c.Name
				if c.Group != "" {
					name = c.Group + "/" + c.Name
				}
				src.Components = append(src.Components, Component{Name: name, Version: c.Version, Ecosystem: ecosystem(c.PURL, ""), PURL: c.PURL})
			}
			walk(c.Components)
		}
	}
	walk(bom.Components)
	return src, nil
}

// cdxTool names the first tool a bill credits: a list of tools up to
// CycloneDX 1.4, an object holding components from 1.5.
func cdxTool(raw json.RawMessage) string {
	type named struct {
		Name string `json:"name"`
	}
	var list []named
	if json.Unmarshal(raw, &list) != nil {
		var obj struct {
			Components []named `json:"components"`
		}
		json.Unmarshal(raw, &obj)
		list = obj.Components
	}
	for _, t := range list {
		if t.Name != "" {
			return t.Name
		}
	}
	return CycloneDX
}

func spdx(b []byte) (Source, error) {
	var doc struct {
		CreationInfo struct {
			Creators []string `json:"creators"`
		} `json:"creationInfo"`
		DocumentDescribes []string `json:"documentDescribes"`
		Packages          []struct {
			SPDXID       string `json:"SPDXID"`
			Name         string `json:"name"`
			VersionInfo  string `json:"versionInfo"`
			ExternalRefs []struct {
				ReferenceType    string `json:"referenceType"`
				ReferenceLocator string `json:"referenceLocator"`
			} `json:"externalRefs"`
		} `json:"packages"`
		Relationships []struct {
			Element string `json:"spdxElementId"`
			Type    string `json:"relationshipType"`
			Related string `json:"relatedSpdxElement"`
		} `json:"relationships"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return Source{}, err
	}
	src := Source{Format: SPDX, Tool: SPDX, Components: []Component{}}
	for _, c := range doc.CreationInfo.Creators {
		if t, ok := strings.CutPrefix(c, "Tool:"); ok {
			src.Tool = toolName(strings.TrimSpace(t))
			break
		}
	}
	// what the document describes is the project scanned, not a package it ships.
	subject := map[string]bool{}
	for _, id := range doc.DocumentDescribes {
		subject[id] = true
	}
	for _, r := range doc.Relationships {
		if r.Element == "SPDXRef-DOCUMENT" && r.Type == "DESCRIBES" {
			subject[r.Related] = true
		}
	}
	for _, p := range doc.Packages {
		if subject[p.SPDXID] {
			continue
		}
		c := Component{Name: p.Name, Version: p.VersionInfo}
		for _, ref := range p.ExternalRefs {
			if ref.ReferenceType == "purl" {
				c.PURL = ref.ReferenceLocator
				break
			}
		}
		c.Ecosystem = ecosystem(c.PURL, "")
		src.Components = append(src.Components, c)
	}
	return src, nil
}

// toolName drops the version SPDX writes onto the tool's name, "syft-1.0.0".
func toolName(t string) string {
	if i := strings.LastIndex(t, "-"); i > 0 && i+1 < len(t) && t[i+1] >= '0' && t[i+1] <= '9' {
		return t[:i]
	}
	return t
}

func grype(absDir string, b []byte) (Source, error) {
	var doc struct {
		Matches    []json.RawMessage `json:"matches"`
		Descriptor struct {
			Name string `json:"name"`
		} `json:"descriptor"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return Source{}, err
	}
	src := Source{Format: Grype, Tool: doc.Descriptor.Name, Advisories: []Advisory{}}
	if src.Tool == "" {
		src.Tool = Grype
	}
	for i, raw := range doc.Matches {
		var m struct {
			Vulnerability struct {
				ID          string `json:"id"`
				Severity    string `json:"severity"`
				Description string `json:"description"`
				Fix         struct {
					Versions []string `json:"versions"`
				} `json:"fix"`
			} `json:"vulnerability"`
			Related []struct {
				ID string `json:"id"`
			} `json:"relatedVulnerabilities"`
			Artifact struct {
				Name      string `json:"name"`
				Version   string `json:"version"`
				Type      string `json:"type"`
				PURL      string `json:"purl"`
				Locations []struct {
					Path string `json:"path"`
				} `json:"locations"`
			} `json:"artifact"`
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			return Source{}, fmt.Errorf("match %d: %w", i, err)
		}
		v, art := m.Vulnerability, m.Artifact
		a := Advisory{
			ID:       v.ID,
			Severity: severity(v.Severity),
			Summary:  firstLine(v.Description),
			Package:  Component{Name: art.Name, Version: art.Version, Ecosystem: ecosystem(art.PURL, art.Type), PURL: art.PURL},
			Fixed:    distinct(nil, v.Fix.Versions...),
			Raw:      raw,
		}
		for _, r := range m.Related {
			if r.ID != v.ID {
				a.Aliases = distinct(a.Aliases, r.ID)
			}
		}
		for _, l := range art.Locations {
			// a directory scan writes each place from the root of the scanned
			// directory, "/package-lock.json", which is not an absolute path.
			if f := relative(absDir, l.Path, true); f != "" {
				a.Files = distinct(a.Files, f)
			}
		}
		src.Advisories = append(src.Advisories, a)
	}
	return src, nil
}

type osvVuln struct {
	ID       string   `json:"id"`
	Summary  string   `json:"summary"`
	Aliases  []string `json:"aliases"`
	Affected []struct {
		Package struct {
			Name      string `json:"name"`
			Ecosystem string `json:"ecosystem"`
		} `json:"package"`
		Ranges []struct {
			Events []map[string]string `json:"events"`
		} `json:"ranges"`
	} `json:"affected"`
	DatabaseSpecific struct {
		Severity string `json:"severity"`
	} `json:"database_specific"`
}

type osvGroup struct {
	IDs         []string `json:"ids"`
	Aliases     []string `json:"aliases"`
	MaxSeverity string   `json:"max_severity"`
}

func osv(absDir string, b []byte) (Source, error) {
	var doc struct {
		Results []struct {
			Source struct {
				Path string `json:"path"`
			} `json:"source"`
			Packages []struct {
				Package struct {
					Name      string `json:"name"`
					Version   string `json:"version"`
					Ecosystem string `json:"ecosystem"`
				} `json:"package"`
				Vulnerabilities []json.RawMessage `json:"vulnerabilities"`
				Groups          []json.RawMessage `json:"groups"`
			} `json:"packages"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return Source{}, err
	}
	src := Source{Format: OSV, Tool: OSV, Advisories: []Advisory{}}
	for _, res := range doc.Results {
		var files []string
		if f := relative(absDir, res.Source.Path, false); f != "" {
			files = []string{f}
		}
		for _, p := range res.Packages {
			pkg := Component{Name: p.Package.Name, Version: p.Package.Version, Ecosystem: ecosystem("", p.Package.Ecosystem)}
			vulns := map[string]osvVuln{}
			var order []string
			for _, raw := range p.Vulnerabilities {
				var v osvVuln
				if err := json.Unmarshal(raw, &v); err != nil {
					return Source{}, fmt.Errorf("%s: %w", pkg.Name, err)
				}
				vulns[v.ID] = v
				order = append(order, v.ID)
			}
			raws := map[string]json.RawMessage{}
			for i, id := range order {
				raws[id] = p.Vulnerabilities[i]
			}
			// a group is one vulnerability under all its ids; a report without
			// groups lists each on its own.
			var groups []osvGroup
			var groupRaw []json.RawMessage
			for _, raw := range p.Groups {
				var g osvGroup
				if err := json.Unmarshal(raw, &g); err != nil {
					return Source{}, fmt.Errorf("%s: %w", pkg.Name, err)
				}
				if len(g.IDs) > 0 {
					groups = append(groups, g)
					groupRaw = append(groupRaw, raw)
				}
			}
			if len(groups) == 0 {
				for _, id := range order {
					groups = append(groups, osvGroup{IDs: []string{id}})
					groupRaw = append(groupRaw, nil)
				}
			}
			for gi, g := range groups {
				a := Advisory{ID: g.IDs[0], Package: pkg, Files: files}
				level := g.MaxSeverity
				var records []json.RawMessage
				for _, id := range g.IDs {
					v, ok := vulns[id]
					if !ok {
						a.Aliases = distinct(a.Aliases, id)
						continue
					}
					records = append(records, raws[id])
					if id != a.ID {
						a.Aliases = distinct(a.Aliases, id)
					}
					for _, al := range v.Aliases {
						if al != a.ID {
							a.Aliases = distinct(a.Aliases, al)
						}
					}
					if a.Summary == "" {
						a.Summary = v.Summary
					}
					if level == "" {
						level = v.DatabaseSpecific.Severity
					}
					a.Fixed = distinct(a.Fixed, fixed(v, p.Package.Name, p.Package.Ecosystem)...)
				}
				for _, al := range g.Aliases {
					if al != a.ID {
						a.Aliases = distinct(a.Aliases, al)
					}
				}
				a.Aliases = without(a.Aliases, a.ID)
				a.Severity = severity(level)
				a.Raw, _ = json.Marshal(struct {
					Group           json.RawMessage   `json:"group,omitempty"`
					Vulnerabilities []json.RawMessage `json:"vulnerabilities"`
				}{groupRaw[gi], records})
				src.Advisories = append(src.Advisories, a)
			}
		}
	}
	return src, nil
}

func fixed(v osvVuln, name, eco string) []string {
	var out []string
	for _, af := range v.Affected {
		if af.Package.Name != name || !strings.EqualFold(af.Package.Ecosystem, eco) {
			continue
		}
		for _, r := range af.Ranges {
			for _, e := range r.Events {
				if f := e["fixed"]; f != "" {
					out = append(out, f)
				}
			}
		}
	}
	return out
}

// severity reads a scanner's rating: a word (Grype's, or the GitHub advisory
// database's in an OSV record) or a CVSS base score. An advisory with no rating
// reads as medium, the way a SARIF result with no level reads as a warning.
func severity(s string) signal.Severity {
	if score, err := strconv.ParseFloat(s, 64); err == nil {
		switch {
		case score >= 7:
			return signal.High
		case score >= 4:
			return signal.Med
		}
		return signal.Low
	}
	switch strings.ToLower(s) {
	case "critical", "high":
		return signal.High
	case "low", "negligible":
		return signal.Low
	}
	return signal.Med
}

// relative makes a path a tool printed project-relative and slashed, or ""
// when it is outside the project. rootRelative reads a rooted path that is not
// inside the project as written from the project's root.
func relative(absDir, p string, rootRelative bool) string {
	if p == "" {
		return ""
	}
	native := filepath.FromSlash(p)
	slashed := filepath.ToSlash(p)
	rooted := filepath.IsAbs(native) || strings.HasPrefix(slashed, "/")
	if rooted {
		if r, err := filepath.Rel(absDir, native); err == nil && filepath.IsAbs(native) && inside(r) {
			return filepath.ToSlash(r)
		}
		if !rootRelative {
			return ""
		}
		slashed = strings.TrimLeft(slashed, "/")
	}
	r := filepath.ToSlash(filepath.Clean(filepath.FromSlash(slashed)))
	if !inside(r) {
		return ""
	}
	return r
}

func inside(r string) bool {
	r = filepath.ToSlash(r)
	return r != "." && r != ".." && !strings.HasPrefix(r, "../") && !filepath.IsAbs(filepath.FromSlash(r)) && !strings.HasPrefix(r, "/")
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(s)
}

func distinct(have []string, add ...string) []string {
	for _, a := range add {
		dup := false
		for _, h := range have {
			if h == a {
				dup = true
				break
			}
		}
		if !dup {
			have = append(have, a)
		}
	}
	return have
}

func without(list []string, drop string) []string {
	var out []string
	for _, s := range list {
		if s != drop {
			out = append(out, s)
		}
	}
	return out
}
