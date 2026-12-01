// Package sarif reads SARIF 2.1.0 logs, the format most scanners and linters
// can write, into the findings the report reads: one source per run, named by
// the tool that wrote it.
package sarif

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dfedoryshchev/warpmap/internal/signal"
)

type artifactLocation struct {
	URI       string `json:"uri"`
	URIBaseID string `json:"uriBaseId"`
}

type rule struct {
	ID                   string `json:"id"`
	DefaultConfiguration struct {
		Level string `json:"level"`
	} `json:"defaultConfiguration"`
}

type run struct {
	Tool struct {
		Driver struct {
			Name  string `json:"name"`
			Rules []rule `json:"rules"`
		} `json:"driver"`
	} `json:"tool"`
	OriginalURIBaseIDs map[string]artifactLocation `json:"originalUriBaseIds"`
	Results            []json.RawMessage           `json:"results"`
}

type result struct {
	RuleID    string `json:"ruleId"`
	RuleIndex *int   `json:"ruleIndex"`
	Rule      *struct {
		ID    string `json:"id"`
		Index *int   `json:"index"`
	} `json:"rule"`
	Kind    string `json:"kind"`
	Level   string `json:"level"`
	Message struct {
		Text string `json:"text"`
	} `json:"message"`
	Locations []struct {
		PhysicalLocation *struct {
			ArtifactLocation artifactLocation `json:"artifactLocation"`
			Region           struct {
				StartLine int `json:"startLine"`
			} `json:"region"`
		} `json:"physicalLocation"`
	} `json:"locations"`
}

// Load reads each log and returns a source per run, in file and run order. A
// log that cannot be read becomes a source named sarif that fails with the
// file's path, so the report names it under its limitations.
func Load(paths []string) []signal.Adapter {
	var out []signal.Adapter
	for _, p := range paths {
		runs, err := read(p)
		if err != nil {
			out = append(out, failed{fmt.Errorf("%s: %w", p, err)})
			continue
		}
		for _, r := range runs {
			out = append(out, source{r})
		}
	}
	return out
}

func read(path string) ([]run, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var log struct {
		Version string `json:"version"`
		Runs    []run  `json:"runs"`
	}
	if err := json.Unmarshal(b, &log); err != nil {
		return nil, err
	}
	if log.Version != "2.1.0" {
		return nil, fmt.Errorf("sarif version %q, want 2.1.0", log.Version)
	}
	return log.Runs, nil
}

type failed struct{ err error }

func (failed) Tool() string { return "sarif" }

func (f failed) Findings(string) ([]signal.Finding, error) { return nil, f.err }

type source struct{ r run }

func (s source) Tool() string {
	if s.r.Tool.Driver.Name == "" {
		return "sarif"
	}
	return s.r.Tool.Driver.Name
}

// Findings maps every result that reports a problem; a result whose kind says
// the check passed or did not apply is not a finding.
func (s source) Findings(dir string) ([]signal.Finding, error) {
	absDir := dir
	if a, err := filepath.Abs(dir); err == nil {
		absDir = a
	}
	var out []signal.Finding
	for i, raw := range s.r.Results {
		var res result
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, fmt.Errorf("%s result %d: %w", s.Tool(), i, err)
		}
		if res.Kind == "pass" || res.Kind == "notApplicable" {
			continue
		}
		id, level := s.rule(res)
		if res.Level != "" {
			level = res.Level
		}
		f := signal.Finding{
			RuleID:    id,
			Severity:  severity(level, res.Kind),
			Message:   res.Message.Text,
			Locations: []signal.Location{},
			Raw:       withoutSnippets(raw),
		}
		if f.Message == "" {
			f.Message = id
		}
		for _, l := range res.Locations {
			if l.PhysicalLocation == nil {
				continue
			}
			p := s.path(absDir, l.PhysicalLocation.ArtifactLocation)
			if p == "" {
				continue
			}
			f.Locations = append(f.Locations, signal.Location{File: p, Line: l.PhysicalLocation.Region.StartLine})
		}
		out = append(out, f)
	}
	return out, nil
}

// rule finds the result's rule id and its default level, by ruleIndex or
// rule.index into the driver's rules, else by id.
func (s source) rule(res result) (id, level string) {
	id = res.RuleID
	idx := res.RuleIndex
	if res.Rule != nil {
		if id == "" {
			id = res.Rule.ID
		}
		if idx == nil {
			idx = res.Rule.Index
		}
	}
	rules := s.r.Tool.Driver.Rules
	if idx != nil && *idx >= 0 && *idx < len(rules) {
		if id == "" {
			id = rules[*idx].ID
		}
		return id, rules[*idx].DefaultConfiguration.Level
	}
	for _, r := range rules {
		if r.ID == id && id != "" {
			return id, r.DefaultConfiguration.Level
		}
	}
	return id, ""
}

// severity follows the level SARIF defines: a result with no level of its
// own or its rule's is a warning when it reports a failure, none otherwise.
func severity(level, kind string) signal.Severity {
	if level == "" {
		level = "warning"
		if kind != "" && kind != "fail" {
			level = "none"
		}
	}
	switch level {
	case "error":
		return signal.High
	case "warning":
		return signal.Med
	}
	return signal.Low
}

// path turns an artifact location into a project-relative, slashed path, or
// "" when it points outside the project or at something that is not a file.
func (s source) path(absDir string, loc artifactLocation) string {
	u := loc.URI
	if base, ok := s.r.OriginalURIBaseIDs[loc.URIBaseID]; ok && base.URI != "" && !isAbs(u) {
		u = strings.TrimSuffix(base.URI, "/") + "/" + u
	}
	p, ok := filePath(u)
	if !ok {
		return ""
	}
	p = filepath.FromSlash(p)
	if filepath.IsAbs(p) {
		r, err := filepath.Rel(absDir, p)
		if err != nil {
			return ""
		}
		p = r
	}
	p = filepath.ToSlash(filepath.Clean(p))
	if p == "." || p == ".." || strings.HasPrefix(p, "../") || strings.HasPrefix(p, "/") {
		return ""
	}
	return p
}

func isAbs(u string) bool {
	return strings.Contains(u, "://") || strings.HasPrefix(u, "/") || drive(u)
}

// drive is a Windows path written as it is, not as a URI, which some tools do:
// its letter is not a scheme.
func drive(u string) bool {
	return len(u) >= 2 && u[1] == ':' && (u[0] >= 'a' && u[0] <= 'z' || u[0] >= 'A' && u[0] <= 'Z')
}

// filePath reads a URI reference by hand: net/url would link the network
// stack into a package that never needs it.
func filePath(u string) (string, bool) {
	if drive(u) {
		return u, true
	}
	scheme, rest, ok := strings.Cut(u, ":")
	if !ok || strings.Contains(scheme, "/") {
		return unescape(u), true
	}
	if !strings.EqualFold(scheme, "file") {
		return "", false
	}
	if after, ok := strings.CutPrefix(rest, "//"); ok {
		host, p, _ := strings.Cut(after, "/")
		if host != "" && !strings.EqualFold(host, "localhost") {
			return "", false
		}
		rest = "/" + p
	}
	p := unescape(rest)
	if len(p) >= 3 && p[0] == '/' && drive(p[1:]) {
		p = p[1:]
	}
	return p, true
}

func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// withoutSnippets is the result as the tool wrote it with every snippet taken
// out: a secret scanner puts the matched text there, and the record is printed
// in a report that gets passed around.
func withoutSnippets(raw json.RawMessage) json.RawMessage {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	b, err := json.Marshal(strip(v))
	if err != nil {
		return nil
	}
	return b
}

func strip(v any) any {
	switch t := v.(type) {
	case map[string]any:
		delete(t, "snippet")
		for k, x := range t {
			t[k] = strip(x)
		}
	case []any:
		for i, x := range t {
			t[i] = strip(x)
		}
	}
	return v
}
