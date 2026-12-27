package trace

import (
	"regexp"
	"strings"
)

var (
	quoted  = regexp.MustCompile(`'(?:[^']|'')*'`)
	comment = regexp.MustCompile(`--[^\n]*`)
	parens  = regexp.MustCompile(`\([^()]*\)`)
	verb    = regexp.MustCompile(`^\s*(select|insert|update|delete)\b`)
	inner   = regexp.MustCompile(`\b(?:select|insert|update|delete)\b`)
	updated = regexp.MustCompile(`^\s*update\s+(?:only\s+)?([a-z_][a-z0-9_]*)`)
	named   = regexp.MustCompile(`\b(?:from|into)\s+([a-z_][a-z0-9_]*)`)
)

// describe names a statement by its verb and table, and never returns any
// other part of it. Statements without data, such as begin, give nothing.
func describe(sql string) (operation, table string) {
	s := comment.ReplaceAllString(quoted.ReplaceAllString(strings.ToLower(sql), "''"), " ")
	// A `from` in parentheses may belong to a subquery or to
	// extract(epoch from ...), so only the outermost level is read.
	for {
		next := parens.ReplaceAllString(s, " ")
		if next == s {
			break
		}
		s = next
	}
	if strings.HasPrefix(strings.TrimSpace(s), "with ") {
		if at := inner.FindStringIndex(s); at != nil {
			s = s[at[0]:]
		}
	}
	m := verb.FindStringSubmatch(s)
	if m == nil {
		return "", ""
	}
	find := named
	if m[1] == "update" {
		find = updated
	}
	if t := find.FindStringSubmatch(s); t != nil {
		table = t[1]
	}
	return strings.ToUpper(m[1]), table
}
