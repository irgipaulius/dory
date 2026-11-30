// Package text normalizes strings for the translation cache key.
package text

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Normalize applies NFC and trims leading and trailing whitespace.
// Interior newlines and spaces are kept.
func Normalize(s string) string {
	return strings.TrimSpace(norm.NFC.String(s))
}

// Chars counts Unicode code points.
func Chars(s string) int {
	return utf8.RuneCountInString(s)
}
