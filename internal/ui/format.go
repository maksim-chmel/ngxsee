package ui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
)

// truncate shortens s to at most w cells, adding an ellipsis.
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r))+1 > w {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

// truncateLeft keeps the end of s, which is the interesting end of a path.
func truncateLeft(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r))+1 > w {
		r = r[1:]
	}
	return "…" + string(r)
}

// pad truncates and pads s to exactly w cells.
func pad(s string, w int, right bool) string {
	s = truncate(s, w)
	gap := w - lipgloss.Width(s)
	if gap <= 0 {
		return s
	}
	if right {
		return strings.Repeat(" ", gap) + s
	}
	return s + strings.Repeat(" ", gap)
}

// printable makes text from files safe to draw: control characters (a terminal
// would obey them) and invisible formatting characters (they can reorder text
// and disguise a name) become "?".
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return '?'
		}
		return r
	}, s)
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// panel draws a rounded box of exactly width x height with its title set into
// the top edge. Lines that do not fit are cut, never wrapped.
func panel(title string, lines []string, width, height int, border lipgloss.AdaptiveColor) string {
	edge := lipgloss.NewStyle().Foreground(border)
	inner := width - 2
	title = truncate(title, inner-3)
	out := []string{edge.Render("╭─ ") + styleTitle.Render(title) +
		edge.Render(" "+strings.Repeat("─", max(inner-lipgloss.Width(title)-3, 0))+"╮")}
	cut := lipgloss.NewStyle().MaxWidth(inner)
	for i := 0; i < height-2; i++ {
		line := ""
		if i < len(lines) {
			line = cut.Render(lines[i])
		}
		line += strings.Repeat(" ", max(inner-lipgloss.Width(line), 0))
		out = append(out, edge.Render("│")+line+edge.Render("│"))
	}
	out = append(out, edge.Render("╰"+strings.Repeat("─", inner)+"╯"))
	return strings.Join(out, "\n")
}

// wrapWords breaks s into lines of at most w cells, at spaces only.
func wrapWords(s string, w int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		switch {
		case line == "":
			line = word
		case lipgloss.Width(line)+1+lipgloss.Width(word) <= w:
			line += " " + word
		default:
			lines = append(lines, line)
			line = word
		}
	}
	return append(lines, line)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return itoa(n) + " " + many
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}
