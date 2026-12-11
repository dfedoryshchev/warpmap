package report

import (
	"encoding/json"
	"strings"
)

// sarifCategory is the run's automationDetails.id. GitHub code scanning takes
// everything up to the last slash as the category, and rejects a file holding
// two runs of one tool and category.
const sarifCategory = "warpmap/"

var sarifTitles = map[string]string{
	"god-module": "God module",
	"cycle":      "Import cycle",
	"dead-code":  "Dead code",
	"untested":   "Untested source files",
}

type sarifText struct {
	Text string `json:"text"`
}

type sarifRule struct {
	ID               string    `json:"id"`
	ShortDescription sarifText `json:"shortDescription"`
	FullDescription  sarifText `json:"fullDescription"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
}

type sarifLocation struct {
	PhysicalLocation struct {
		ArtifactLocation struct {
			URI string `json:"uri"`
		} `json:"artifactLocation"`
		Region *sarifRegion `json:"region,omitempty"`
	} `json:"physicalLocation"`
}

type sarifResult struct {
	RuleID              string            `json:"ruleId"`
	RuleIndex           int               `json:"ruleIndex"`
	Level               string            `json:"level"`
	Message             sarifText         `json:"message"`
	Locations           []sarifLocation   `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
}

type sarifRun struct {
	Tool struct {
		Driver struct {
			Name           string      `json:"name"`
			Version        string      `json:"version,omitempty"`
			InformationURI string      `json:"informationUri"`
			Rules          []sarifRule `json:"rules"`
		} `json:"driver"`
	} `json:"tool"`
	AutomationDetails struct {
		ID string `json:"id"`
	} `json:"automationDetails"`
	Results []sarifResult `json:"results"`
}

type sarifDoc struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

// SARIF renders warpmap's own findings, the items of the maturity rows that
// point at files, as one SARIF 2.1.0 run. The findings other tools wrote stay
// with those tools and are never in it. ruleId is the finding's kind, the
// middle of its id, and the id itself is the result's fingerprint. Every result
// is a note: the maturity rows measure and do not rate.
func (r Report) SARIF() ([]byte, error) {
	run := sarifRun{Results: []sarifResult{}}
	run.Tool.Driver.Name = "warpmap"
	run.Tool.Driver.Version = r.Version
	run.Tool.Driver.InformationURI = "https://github.com/dfedoryshchev/warpmap"
	run.Tool.Driver.Rules = []sarifRule{}
	run.AutomationDetails.ID = sarifCategory
	for _, m := range r.Maturity {
		title, ok := sarifTitles[m.Kind]
		if !ok {
			continue
		}
		index := len(run.Tool.Driver.Rules)
		run.Tool.Driver.Rules = append(run.Tool.Driver.Rules, sarifRule{
			ID:               m.Kind,
			ShortDescription: sarifText{title},
			FullDescription:  sarifText{"Measured as " + m.Measured + "."},
		})
		for _, it := range m.Items {
			res := sarifResult{
				RuleID:              m.Kind,
				RuleIndex:           index,
				Level:               "note",
				Message:             sarifText{it.Message},
				Locations:           []sarifLocation{},
				PartialFingerprints: map[string]string{"warpmapId/v1": it.ID},
			}
			for _, l := range it.Locations {
				var loc sarifLocation
				loc.PhysicalLocation.ArtifactLocation.URI = uriPath(l.File)
				if l.Line > 0 {
					loc.PhysicalLocation.Region = &sarifRegion{StartLine: l.Line}
				}
				res.Locations = append(res.Locations, loc)
			}
			run.Results = append(run.Results, res)
		}
	}
	b, err := json.MarshalIndent(sarifDoc{
		Schema:  "https://json.schemastore.org/sarif-2.1.0.json",
		Version: "2.1.0",
		Runs:    []sarifRun{run},
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// uriPath percent-encodes a slashed path for a relative URI. net/url would do
// it, but it sits under net, which linkage_test.go keeps out of this package.
func uriPath(p string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		c := p[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("-._~/", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}
