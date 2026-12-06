// Package mentions extracts @username mentions from plain text or Markdown.
// It deliberately has no dependency on the store to keep parsing reusable.
package mentions

import (
	"regexp"
	"strings"
)

var re = regexp.MustCompile(`(?:^|[^A-Za-z0-9_@])@([A-Za-z0-9][A-Za-z0-9_-]{1,31})`)

// Extract returns unique lowercase usernames in first-seen order.
func Extract(text string) []string {
	matches := re.FindAllStringSubmatch(text, -1)
	seen := map[string]bool{}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		u := strings.ToLower(m[1])
		if seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}
