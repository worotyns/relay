// Package collections parses Markdown collection references.
//
// Reference syntax:
//
//	%collection      collection in the current Space
//	%space/collection collection in another Space
//
// Unresolved references stay literal in the rendered Markdown. `%`-encoded
// URL fragments such as %20 do not match because a reference must start with
// a letter.
package collections

import (
	"regexp"
	"strings"
)

// Ref is one parsed collection reference.
type Ref struct {
	// SpaceSlug is empty for a reference in the current Space.
	SpaceSlug string
	// Slug is the collection slug.
	Slug string
}

var (
	refPattern  = regexp.MustCompile(`(?i)(?:^|[\s(])%([a-z][a-z0-9-]*)(?:/([a-z][a-z0-9-]*))?\b`)
	slugPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)
)

// Extract returns unique collection references in first-seen order.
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
			ref = Ref{SpaceSlug: first, Slug: second}
		}
		if !slugPattern.MatchString(ref.Slug) || seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out
}

// Reference renders the canonical token for a collection in the current Space.
func Reference(slug string) string {
	return "%" + strings.ToLower(strings.TrimSpace(slug))
}
