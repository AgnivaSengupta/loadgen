package term

import (
	"strings"
	"unicode/utf8"
)

// Width is the number of visible cells in s, ignoring ANSI escape sequences.
// Every rune counts as one cell (the UI avoids wide characters).
func Width(s string) int {
	w := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i = skipEscape(s, i)
			continue
		}
		_, n := utf8.DecodeRuneInString(s[i:])
		i += n
		w++
	}
	return w
}

func skipEscape(s string, i int) int {
	i++ // ESC
	if i < len(s) && s[i] == '[' {
		i++
		for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
			i++
		}
		return i + 1
	}
	return i + 1
}

// Truncate cuts s to at most w visible cells, keeping escape sequences, and
// ends with "…" when something was cut.
func Truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if Width(s) <= w {
		return s
	}
	var b strings.Builder
	cells := 0
	styled := false
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			j := skipEscape(s, i)
			if j > len(s) {
				j = len(s)
			}
			b.WriteString(s[i:j])
			styled = true
			i = j
			continue
		}
		if cells == w-1 {
			b.WriteString("…")
			break
		}
		_, n := utf8.DecodeRuneInString(s[i:])
		b.WriteString(s[i : i+n])
		i += n
		cells++
	}
	if styled {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

// Fit truncates or right-pads s to exactly w cells.
func Fit(s string, w int) string {
	s = Truncate(s, w)
	if pad := w - Width(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

// FitRight truncates or left-pads s to exactly w cells.
func FitRight(s string, w int) string {
	s = Truncate(s, w)
	if pad := w - Width(s); pad > 0 {
		s = strings.Repeat(" ", pad) + s
	}
	return s
}

// Center pads s on both sides to w cells.
func Center(s string, w int) string {
	s = Truncate(s, w)
	pad := w - Width(s)
	if pad <= 0 {
		return s
	}
	return strings.Repeat(" ", pad/2) + s + strings.Repeat(" ", pad-pad/2)
}
