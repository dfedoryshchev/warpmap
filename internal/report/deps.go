package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/deps"
	"github.com/dfedoryshchev/warpmap/internal/signal"
)

var formatName = map[string]string{
	deps.CycloneDX: "CycloneDX",
	deps.SPDX:      "SPDX",
	deps.Grype:     "Grype report",
	deps.OSV:       "OSV-Scanner report",
}

var severityRank = map[signal.Severity]int{signal.High: 0, signal.Med: 1, signal.Low: 2}

// inventory is every component the bills list, once each by purl (by
// ecosystem, name and version when it has none), in that order.
func inventory(s deps.Set) []deps.Component {
	seen := map[string]bool{}
	out := []deps.Component{}
	for _, src := range s.Sources {
		for _, c := range src.Components {
			key := c.PURL
			if key == "" {
				key = c.Ecosystem + "\x00" + c.Name + "\x00" + c.Version
			}
			if !seen[key] {
				seen[key] = true
				out = append(out, c)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Ecosystem != b.Ecosystem {
			return a.Ecosystem < b.Ecosystem
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Version < b.Version
	})
	return out
}

type advisory struct {
	ID          string          `json:"id"`
	Aliases     []string        `json:"aliases"`
	Severity    signal.Severity `json:"severity"`
	Summary     string          `json:"summary,omitempty"`
	SourceTools []string        `json:"source_tools"`
}

func (a advisory) names(id string) bool {
	if a.ID == id {
		return true
	}
	for _, al := range a.Aliases {
		if al == id {
			return true
		}
	}
	return false
}

type vulnerable struct {
	deps.Component
	High       int        `json:"high"`
	Medium     int        `json:"medium"`
	Low        int        `json:"low"`
	Advisories []advisory `json:"advisories"`
	FixedIn    []string   `json:"fixed_in"`
	Files      []string   `json:"files"`
}

// vulnerablePackages rolls the advisories up per package. Two scanners naming
// one vulnerability by different ids, an advisory and its CVE, share an alias,
// so it is counted once at the higher of their ratings.
func vulnerablePackages(s deps.Set) []vulnerable {
	var out []*vulnerable
	byPkg := map[string]*vulnerable{}
	for _, src := range s.Sources {
		for _, a := range src.Advisories {
			key := a.Package.Ecosystem + "\x00" + a.Package.Name + "\x00" + a.Package.Version
			v := byPkg[key]
			if v == nil {
				v = &vulnerable{Component: a.Package, FixedIn: []string{}, Files: []string{}}
				byPkg[key] = v
				out = append(out, v)
			}
			if v.PURL == "" {
				v.PURL = a.Package.PURL
			}
			v.FixedIn = appendNew(v.FixedIn, a.Fixed...)
			v.Files = appendNew(v.Files, a.Files...)
			ids := append([]string{a.ID}, a.Aliases...)
			var same *advisory
			for i := range v.Advisories {
				for _, id := range ids {
					if v.Advisories[i].names(id) {
						same = &v.Advisories[i]
					}
				}
			}
			if same == nil {
				v.Advisories = append(v.Advisories, advisory{ID: a.ID, Aliases: []string{}, Severity: a.Severity, Summary: a.Summary})
				same = &v.Advisories[len(v.Advisories)-1]
			}
			for _, id := range ids {
				if id != same.ID {
					same.Aliases = appendNew(same.Aliases, id)
				}
			}
			if severityRank[a.Severity] < severityRank[same.Severity] {
				same.Severity = a.Severity
			}
			if same.Summary == "" {
				same.Summary = a.Summary
			}
			same.SourceTools = appendNew(same.SourceTools, src.Tool)
		}
	}
	list := make([]vulnerable, len(out))
	for i, v := range out {
		sort.SliceStable(v.Advisories, func(i, j int) bool {
			return severityRank[v.Advisories[i].Severity] < severityRank[v.Advisories[j].Severity]
		})
		for _, a := range v.Advisories {
			switch a.Severity {
			case signal.High:
				v.High++
			case signal.Med:
				v.Medium++
			default:
				v.Low++
			}
		}
		list[i] = *v
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.High != b.High {
			return a.High > b.High
		}
		if a.Medium != b.Medium {
			return a.Medium > b.Medium
		}
		if a.Low != b.Low {
			return a.Low > b.Low
		}
		return a.Name < b.Name
	})
	return list
}

func appendNew(have []string, add ...string) []string {
	for _, a := range add {
		dup := false
		for _, h := range have {
			dup = dup || h == a
		}
		if !dup {
			have = append(have, a)
		}
	}
	return have
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func (r Report) writeDeps(b *strings.Builder) {
	if r.Deps == nil {
		return
	}
	b.WriteString("## dependencies\n\n")
	b.WriteString("Read from the files given with `--deps`; warpmap ran none of the tools that wrote them.\n\n")
	var bills, reports []deps.Source
	for _, src := range r.Deps.Sources {
		if src.Format == deps.Grype || src.Format == deps.OSV {
			reports = append(reports, src)
		} else {
			bills = append(bills, src)
		}
	}

	if len(bills) == 0 {
		b.WriteString("- inventory: no SBOM given\n")
	} else {
		comps := inventory(*r.Deps)
		eco := map[string]int{}
		for _, c := range comps {
			eco[c.Ecosystem]++
		}
		fmt.Fprintf(b, "- inventory: %s", plural(len(comps), "component"))
		if len(comps) > 0 {
			fmt.Fprintf(b, " (%s)", tally(eco))
		}
		b.WriteString("\n")
		for _, src := range bills {
			fmt.Fprintf(b, "  - `%s` - %s from %s, %s\n", src.File, formatName[src.Format], src.Tool, plural(len(src.Components), "component"))
		}
	}

	vuln := vulnerablePackages(*r.Deps)
	switch {
	case len(reports) == 0:
		b.WriteString("- vulnerable packages: no vulnerability report given\n")
	case len(vuln) == 0:
		b.WriteString("- vulnerable packages: none\n")
	default:
		var high, med, low int
		for _, v := range vuln {
			high, med, low = high+v.High, med+v.Medium, low+v.Low
		}
		fmt.Fprintf(b, "- vulnerable packages: %d, with %s (high %d, medium %d, low %d)\n",
			len(vuln), pluralAdvisories(high+med+low), high, med, low)
	}
	for _, src := range reports {
		fmt.Fprintf(b, "  - `%s` - %s from %s, %s\n", src.File, formatName[src.Format], src.Tool, pluralAdvisories(len(src.Advisories)))
	}
	for _, v := range vuln {
		var counts, ids []string
		for _, c := range []struct {
			name string
			n    int
		}{{"high", v.High}, {"medium", v.Medium}, {"low", v.Low}} {
			if c.n > 0 {
				counts = append(counts, fmt.Sprintf("%s %d", c.name, c.n))
			}
		}
		for _, a := range v.Advisories {
			ids = append(ids, a.ID)
		}
		fmt.Fprintf(b, "- `%s` %s (%s) - %s - %s", v.Name, v.Version, v.Ecosystem, strings.Join(counts, ", "), strings.Join(ids, ", "))
		if len(v.FixedIn) > 0 {
			fmt.Fprintf(b, " - fixed in %s", strings.Join(v.FixedIn, ", "))
		}
		if len(v.Files) > 0 {
			files := make([]string, len(v.Files))
			for i, f := range v.Files {
				files[i] = "`" + f + "`"
			}
			b.WriteString(" - " + name(files, ", "))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
}

func pluralAdvisories(n int) string {
	if n == 1 {
		return "1 advisory"
	}
	return fmt.Sprintf("%d advisories", n)
}

type depSource struct {
	File       string `json:"file"`
	Format     string `json:"format"`
	Tool       string `json:"tool"`
	Components int    `json:"components"`
	Advisories int    `json:"advisories"`
}

type dependencies struct {
	Sources    []depSource      `json:"sources"`
	Components []deps.Component `json:"components"`
	Vulnerable []vulnerable     `json:"vulnerable"`
}

func (r Report) depsJSON() *dependencies {
	if r.Deps == nil {
		return nil
	}
	d := &dependencies{Sources: []depSource{}, Components: inventory(*r.Deps), Vulnerable: vulnerablePackages(*r.Deps)}
	for _, src := range r.Deps.Sources {
		d.Sources = append(d.Sources, depSource{File: src.File, Format: src.Format, Tool: src.Tool, Components: len(src.Components), Advisories: len(src.Advisories)})
	}
	return d
}
