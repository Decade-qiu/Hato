package agent

import (
	"net/url"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Rewrite only the reviewer's own disposable checkout. The CLI may cite a
// deleted file, so this is a text transformation, independent of file state.
func (r *Result) RelativePaths(dir string) {
	root := filepath.ToSlash(dir)
	escaped := (&url.URL{Path: root}).EscapedPath()
	for _, field := range []*string{&r.Review, &r.Warning, &r.Error} {
		*field = stripWorkspace(*field, root)
		if escaped != root {
			*field = stripWorkspace(*field, escaped)
		}
	}
}

// Keep line numbers, link fragments and URL escapes in the relative part.
// Match path boundaries so a sibling like "codex-tmp" or a remote URL that
// happens to contain the same path is left alone.
func stripWorkspace(text, root string) string {
	var out strings.Builder
	for {
		before, after, found := strings.Cut(text, root)
		if !found || root == "" {
			if out.Len() == 0 {
				return text
			}
			out.WriteString(text)
			return out.String()
		}
		prefix := strings.TrimSuffix(before, "file://")
		prefix = strings.TrimSuffix(prefix, "file://localhost")
		left, _ := utf8.DecodeLastRuneInString(prefix)
		right, _ := utf8.DecodeRuneInString(after)
		start := pathBoundary(left)
		switch {
		case start && right == '/' && after != "/.." && !strings.HasPrefix(after, "/../"):
			out.WriteString(prefix)
			after = strings.TrimLeft(after, "/")
			// A link to the checkout itself still needs a target.
			if after == "" || strings.IndexByte(" \t\n\r`'\"#?)}>]", after[0]) >= 0 {
				out.WriteByte('.')
			}
		case start && pathBoundary(right):
			out.WriteString(prefix)
			out.WriteByte('.')
		default:
			out.WriteString(before)
			out.WriteString(root)
		}
		text = after
	}
}

func pathBoundary(r rune) bool {
	return r == utf8.RuneError || unicode.IsSpace(r) || strings.ContainsRune("<>=|`", r) ||
		(unicode.IsPunct(r) && !strings.ContainsRune("./_-\\%", r))
}
