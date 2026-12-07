package tui

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/agniv/loadgen/internal/term"
)

// ---- styling ----------------------------------------------------------------

const reset = "\x1b[0m"

const (
	cAccent  = "38;5;111"
	cGreen   = "38;5;114"
	cYellow  = "38;5;221"
	cRed     = "38;5;203"
	cMagenta = "38;5;141"
	cBlue    = "38;5;75"
	cOrange  = "38;5;215"
	cText    = "38;5;252"
	cDim     = "38;5;245"
	cFaint   = "38;5;239"
	cBorder  = "38;5;240"
	bgSel    = "48;5;237"
	bgBar    = "48;5;235" // panel title bars
	bgModal  = "48;5;234" // floating cards
)

func st(code, s string) string { return "\x1b[" + code + "m" + s + reset }
func bold(s string) string     { return st("1", s) }
func dim(s string) string      { return st(cDim, s) }

// withBG applies a background to a whole styled line, surviving inner resets.
func withBG(line, bg string) string {
	pre := "\x1b[" + bg + "m"
	return pre + strings.ReplaceAll(line, reset, reset+pre) + reset
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			j := i + 1
			if j < len(s) && s[j] == '[' {
				j++
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
			}
			i = j + 1
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// keyHint renders "key label" pairs for footers.
func keyHint(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, st("1;"+cText, pairs[i])+" "+dim(pairs[i+1]))
	}
	return strings.Join(parts, st(cFaint, " │ "))
}

// ---- layout -----------------------------------------------------------------

// box draws a flat panel: a shaded title bar (hint right-aligned in it), body
// rows padded by one cell each side, and a blank spacer row. Body area is
// (w-2)×(h-2), so callers size content the same as for a bordered box.
func box(title, hint string, body []string, w, h int, focused bool) []string {
	if w < 4 || h < 2 {
		return blank(w, h)
	}
	head := " " + st("1;"+cText, title)
	if focused {
		head = st(cAccent, "▌") + st("1;"+cAccent, title)
	}
	if hint != "" {
		right := dim(hint) + " "
		if pad := w - term.Width(head) - term.Width(right); pad >= 1 {
			head += strings.Repeat(" ", pad) + right
		}
	}
	out := make([]string, 0, h)
	out = append(out, withBG(term.Fit(head, w), bgBar))
	for i := 0; i < h-2; i++ {
		line := ""
		if i < len(body) {
			line = body[i]
		}
		out = append(out, " "+term.Fit(line, w-2)+" ")
	}
	return append(out, strings.Repeat(" ", w))
}

// modalBox draws a floating card: thin border, centered title, solid background.
func modalBox(title string, body []string, w, h int) []string {
	if w < 6 || h < 2 {
		return blank(w, h)
	}
	t := " " + title + " "
	if term.Width(t) > w-4 {
		t = term.Truncate(t, w-4)
	}
	tw := term.Width(t)
	l := (w - 2 - tw) / 2
	out := make([]string, 0, h)
	out = append(out, st(cBorder, "┌"+strings.Repeat("─", l))+st("1;"+cAccent, t)+st(cBorder, strings.Repeat("─", w-2-tw-l)+"┐"))
	for i := 0; i < h-2; i++ {
		line := ""
		if i < len(body) {
			line = body[i]
		}
		out = append(out, st(cBorder, "│")+term.Fit(line, w-2)+st(cBorder, "│"))
	}
	out = append(out, st(cBorder, "└"+strings.Repeat("─", w-2)+"┘"))
	for i := range out {
		out[i] = withBG(out[i], bgModal)
	}
	return out
}

func blank(w, h int) []string {
	out := make([]string, h)
	for i := range out {
		out[i] = strings.Repeat(" ", max(w, 0))
	}
	return out
}

// hstack places blocks side by side. Each block's lines must share one width.
func hstack(gap int, blocks ...[]string) []string {
	h := 0
	for _, b := range blocks {
		h = max(h, len(b))
	}
	sp := strings.Repeat(" ", gap)
	if gap == 1 {
		sp = st(cFaint, "│") // thin divider between side-by-side panels
	}
	out := make([]string, h)
	for i := 0; i < h; i++ {
		var sb strings.Builder
		for j, b := range blocks {
			if j > 0 {
				sb.WriteString(sp)
			}
			w := 0
			if len(b) > 0 {
				w = term.Width(b[0])
			}
			if i < len(b) {
				sb.WriteString(term.Fit(b[i], w))
			} else {
				sb.WriteString(strings.Repeat(" ", w))
			}
		}
		out[i] = sb.String()
	}
	return out
}

// split divides total width into n parts with gaps.
func split(total, n, gap int) []int {
	ws := make([]int, n)
	avail := total - gap*(n-1)
	for i := range ws {
		ws[i] = avail / n
	}
	for i := 0; i < avail%n; i++ {
		ws[i]++
	}
	return ws
}

// overlay draws a modal over a dimmed copy of the base frame.
func overlay(base []string, modal []string, w, h int) []string {
	mw := 0
	if len(modal) > 0 {
		mw = term.Width(modal[0])
	}
	x := max((w-mw)/2, 0)
	y := max((h-len(modal))/2, 0)
	out := make([]string, len(base))
	for i, line := range base {
		plain := []rune(stripANSI(line))
		if i >= y && i < y+len(modal) {
			left := string(plain[:min(x, len(plain))])
			rightStart := x + mw
			right := ""
			if rightStart < len(plain) {
				right = string(plain[rightStart:])
			}
			out[i] = st(cFaint, term.Fit(left, x)) + modal[i-y] + st(cFaint, right)
		} else {
			out[i] = st(cFaint, string(plain))
		}
	}
	return out
}

// scrollWindow returns the first visible index so sel stays in view.
func scrollWindow(sel, offset, visible, n int) int {
	if visible <= 0 {
		return 0
	}
	if sel < offset {
		offset = sel
	}
	if sel >= offset+visible {
		offset = sel - visible + 1
	}
	return max(0, min(offset, max(n-visible, 0)))
}

// ---- small graphics ---------------------------------------------------------

func bar(frac float64, w int, color string) string {
	frac = math.Max(0, math.Min(1, frac))
	n := int(math.Round(frac * float64(w)))
	if n == 0 && frac > 0 {
		return st(color, "▏") + strings.Repeat(" ", w-1)
	}
	return st(color, strings.Repeat("█", n)) + strings.Repeat(" ", w-n)
}

// sparkline draws vals scaled from 0 to max, or from min to max when relative
// is set (better for latencies, which rarely approach zero).
func sparkline(vals []float64, w int, color string, relative ...bool) string {
	if w <= 0 {
		return ""
	}
	if len(vals) > w {
		vals = vals[len(vals)-w:]
	}
	mx, mn := 0.0, math.Inf(1)
	for _, v := range vals {
		mx = math.Max(mx, v)
		if v > 0 {
			mn = math.Min(mn, v)
		}
	}
	lo := 0.0
	if len(relative) > 0 && relative[0] && !math.IsInf(mn, 1) && mx > mn {
		lo = mn - (mx-mn)*0.15 // keep the lowest point visible
	}
	ticks := []rune("▁▂▃▄▅▆▇█")
	var b strings.Builder
	for _, v := range vals {
		i := 0
		if mx > lo && v > 0 {
			i = int(math.Round(math.Max(0, v-lo) / (mx - lo) * float64(len(ticks)-1)))
		}
		b.WriteRune(ticks[i])
	}
	return st(color, b.String()) + strings.Repeat(" ", w-len(vals))
}

// niceMax rounds up to 1, 2 or 5 × 10^k.
func niceMax(v float64) float64 {
	if v <= 0 {
		return 1
	}
	p := math.Pow(10, math.Floor(math.Log10(v)))
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if v <= m*p {
			return m * p
		}
	}
	return 10 * p
}

// ---- text input -------------------------------------------------------------

type input struct {
	r   []rune
	cur int
}

func newInput(s string) *input { r := []rune(s); return &input{r: r, cur: len(r)} }

func (in *input) String() string { return string(in.r) }

func (in *input) key(k term.Key) bool {
	switch k.Code {
	case term.KRune:
		in.r = append(in.r[:in.cur], append([]rune{k.Rune}, in.r[in.cur:]...)...)
		in.cur++
	case term.KBackspace:
		if in.cur > 0 {
			in.r = append(in.r[:in.cur-1], in.r[in.cur:]...)
			in.cur--
		}
	case term.KDelete:
		if in.cur < len(in.r) {
			in.r = append(in.r[:in.cur], in.r[in.cur+1:]...)
		}
	case term.KLeft:
		in.cur = max(0, in.cur-1)
	case term.KRight:
		in.cur = min(len(in.r), in.cur+1)
	case term.KHome:
		in.cur = 0
	case term.KEnd:
		in.cur = len(in.r)
	case term.KCtrl:
		switch k.Rune {
		case 'a':
			in.cur = 0
		case 'e':
			in.cur = len(in.r)
		case 'u':
			in.r = in.r[in.cur:]
			in.cur = 0
		case 'k':
			in.r = in.r[:in.cur]
		case 'w':
			i := in.cur
			for i > 0 && in.r[i-1] == ' ' {
				i--
			}
			for i > 0 && in.r[i-1] != ' ' {
				i--
			}
			in.r = append(in.r[:i], in.r[in.cur:]...)
			in.cur = i
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// view renders the input in w cells, scrolling horizontally to keep the cursor
// visible. The cursor is drawn in reverse video.
func (in *input) view(w int, focused bool) string {
	if w <= 0 {
		return ""
	}
	if !focused {
		return term.Fit(st(cText, string(in.r)), w)
	}
	start := 0
	if in.cur >= w {
		start = in.cur - w + 1
	}
	end := min(len(in.r), start+w)
	var b strings.Builder
	b.WriteString("\x1b[" + cText + "m")
	for i := start; i < end; i++ {
		if i == in.cur {
			b.WriteString("\x1b[7m" + string(in.r[i]) + "\x1b[27m")
		} else {
			b.WriteRune(in.r[i])
		}
	}
	if in.cur == end && end-start < w {
		b.WriteString("\x1b[7m \x1b[27m")
	}
	b.WriteString(reset)
	return term.Fit(b.String(), w)
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }
