package hmi

import (
	"strings"
	"unicode/utf8"
)

// padLine truncates or right-pads s to exactly w runes.
func padLine(s string, w int) string {
	if w <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) > w {
		return string(runes[:w])
	}
	if len(runes) < w {
		return s + strings.Repeat(" ", w-len(runes))
	}
	return s
}

// padScreen pads or truncates lines to exactly h lines of w columns.
func padScreen(lines []string, w, h int) []string {
	out := make([]string, h)
	for i := 0; i < h; i++ {
		s := ""
		if i < len(lines) {
			s = lines[i]
		}
		out[i] = padLine(s, w)
	}
	return out
}

// splitFixed splits s into chunks of at most w runes.
func splitFixed(s string, w int) []string {
	if w <= 0 {
		return nil
	}
	runes := []rune(s)
	var out []string
	for len(runes) > w {
		out = append(out, string(runes[:w]))
		runes = runes[w:]
	}
	if len(runes) > 0 {
		out = append(out, string(runes))
	}
	return out
}

// titleCase upper-cases the first rune of s (used for "white" -> "White").
func titleCase(s string) string {
	r := []rune(s)
	if len(r) > 0 && r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

// equalLines reports whether two screens are identical.
func equalLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// runeLen is a small helper kept for clarity at call sites.
func runeLen(s string) int { return utf8.RuneCountInString(s) }
