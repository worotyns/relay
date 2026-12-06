// Package artifacts parses Markdown artifact references.
//
// Reference syntax:
//
//	$artifact.md      artifact in the current Space (.md is optional)
//	$space/artifact.md artifact in another Space
//
// Unresolved references stay literal in the rendered Markdown.
package artifacts

import (
	"regexp"
	"strings"
)

// Ref is one parsed artifact reference.
type Ref struct {
	// SpaceSlug is empty for a reference in the current Space.
	SpaceSlug string
	// Slug is the artifact slug with any .md suffix removed.
	Slug string
}

var (
	refPattern  = regexp.MustCompile(`(?i)(?:^|[\s(])\$([a-z][a-z0-9_-]*)(?:/([a-z][a-z0-9_-]*))?(?:\.md)?\b`)
	slugPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,79}$`)
)

// Extract returns unique artifact references in first-seen order.
func Extract(content string) []Ref {
	matches := refPattern.FindAllStringSubmatch(content, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]Ref, 0, len(matches))
	seen := map[Ref]bool{}
	for _, m := range matches {
		first := strings.ToLower(m[1])
		second := strings.ToLower(m[2])
		ref := Ref{Slug: first}
		if second != "" {
			ref.SpaceSlug = first
			ref.Slug = second
		}
		if !ValidSlug(ref.Slug) {
			continue
		}
		if ref.SpaceSlug != "" && !ValidSlug(ref.SpaceSlug) {
			continue
		}
		if seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out
}

// NormalizeSlug lowercases a slug and removes a trailing .md.
func NormalizeSlug(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	raw = strings.TrimPrefix(raw, "$")
	raw = strings.TrimSuffix(raw, ".md")
	return raw
}

// ValidSlug reports whether raw is a safe artifact slug.
func ValidSlug(raw string) bool {
	return slugPattern.MatchString(raw)
}

// Reference renders a canonical Markdown reference for a slug.
func Reference(slug string) string { return "$" + slug + ".md" }
