// Package shellarg quotes an argument of a command that is printed for someone
// to copy into a shell.
package shellarg

import (
	"strings"
	"unicode"
)

// Quote returns s as one shell argument: unchanged when no shell would split or
// expand it, else in double quotes, which cmd.exe and PowerShell read as well
// as a POSIX shell. A POSIX shell expands some characters in those too, so a
// value with any of them is in single quotes instead.
func Quote(s string) string {
	plain := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("/._-:+=", r)
	}
	switch {
	case s != "" && strings.IndexFunc(s, func(r rune) bool { return !plain(r) }) < 0:
		return s
	case !strings.ContainsAny(s, "\"$`\\!"):
		return `"` + s + `"`
	default:
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
}
