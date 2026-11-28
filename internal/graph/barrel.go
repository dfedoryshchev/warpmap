package graph

import (
	"os"
	"regexp"
)

var (
	commentRe = regexp.MustCompile(`//[^\n]*|/\*[\s\S]*?\*/`)
	barrelRe  = regexp.MustCompile(
		`^(?:\s*export\s+(?:type\s+)?(?:\*(?:\s+as\s+[\w$]+)?|\{[^}]*\})\s*from\s*['"][^'"]+['"]\s*;?)+\s*$`)
)

// IsBarrel reports whether every statement of a ts or js source is a re-export,
// `export ... from` or `export * from`; comments and blank lines do not count.
func IsBarrel(path, src string) bool {
	if !hasExt(path, tsExts) {
		return false
	}
	return barrelRe.MatchString(commentRe.ReplaceAllString(src, ""))
}

// Gods ranks the god modules of g, as GodModules ranks every file, leaving out
// the re-export barrels it counts instead.
func Gods(g Graph) (gods []Module, barrels int) {
	for _, m := range GodModules(g) {
		if !m.IsGod() {
			break
		}
		if src, err := os.ReadFile(m.File); err == nil && IsBarrel(m.File, string(src)) {
			barrels++
			continue
		}
		gods = append(gods, m)
	}
	return gods, barrels
}
