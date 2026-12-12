package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/maksim-chmel/ngxsee/internal/nginx"
)

const (
	minWidth   = 44
	minHeight  = 16
	wideFrom   = 80
	summaryH   = 6
	minExtra   = 5
	maxNotice  = 8
	minDetails = 9
)

func (m Model) tooSmall() bool { return m.width < minWidth || m.height < minHeight }

// View implements tea.Model.
func (m Model) View() string {
	if !m.ready {
		return "loading…"
	}
	if m.tooSmall() {
		text := fmt.Sprintf("Make the window at least %dx%d. q quits.", minWidth, minHeight)
		return lipgloss.NewStyle().Width(max(m.width, 1)).Render(text)
	}
	var body string
	if m.helping {
		body = m.helpView(m.width, m.bodyHeight())
	} else {
		body = m.panels()
	}
	parts := append(m.banners(), body, m.footerView())
	return lipgloss.NewStyle().MaxWidth(m.width).MaxHeight(m.height).Render(strings.Join(parts, "\n"))
}

func (m Model) banners() []string {
	if m.err == nil {
		return nil
	}
	return []string{styleErr.Render(truncate(" ✕ "+printable(m.err.Error()), m.width))}
}

func (m Model) bodyHeight() int {
	return max(m.height-len(m.banners())-lipgloss.Height(m.footerView()), 3)
}

func (m Model) footerView() string {
	if m.searching {
		return styleWarn.Render(truncate(" search: "+printable(m.filter)+"▏  (Enter keeps it, Esc clears it)", m.width))
	}
	if m.note != "" {
		return styleAccent.Render(truncate(" "+printable(m.note), m.width))
	}
	return m.keyBar()
}

func (m Model) keyBar() string {
	if m.helping {
		return hint("↑↓", "scroll") + hint("esc", "close help") + hint("q", "close")
	}
	hints := []string{hint("↑↓", "select"), hint("/", "search"), hint("a", "attention"), hint("s", "sort"), hint("r", "reload")}
	tail := hint("?", "help") + hint("q", "quit")
	line := ""
	for _, h := range hints {
		if lipgloss.Width(line+h+tail) > m.width {
			break
		}
		line += h
	}
	return line + tail
}

func hint(key, label string) string {
	return " " + styleTitle.Render(key) + " " + styleDim.Render(label) + " "
}

// ---- layout ------------------------------------------------------------------

func (m Model) leftWidth() int {
	if m.width < wideFrom {
		return m.width
	}
	return min(max(m.width*2/5, 36), 52)
}

func (m Model) panels() string {
	h := m.bodyHeight()
	left := m.leftWidth()
	if m.width < wideFrom { // stacked: summary, list, details
		list := max((h-summaryH)/2, 5)
		details := max(h-summaryH-list, 4)
		return strings.Join([]string{
			panel(m.summaryTitle(), m.summaryLines(left-2), left, summaryH, colBorder),
			m.listPanel(left, list),
			m.detailsPanel(left, details),
		}, "\n")
	}
	col := strings.Join([]string{
		panel(m.summaryTitle(), m.summaryLines(left-2), left, summaryH, colBorder),
		m.listPanel(left, h-summaryH),
	}, "\n")
	return lipgloss.JoinHorizontal(lipgloss.Top, col, m.rightColumn(m.width-left, h))
}

func (m Model) visibleRows() int {
	h := m.bodyHeight()
	if m.width < wideFrom {
		return max((h-summaryH)/2, 5) - 2
	}
	return h - summaryH - 2
}

func (m Model) summaryTitle() string {
	if m.source != "" {
		return "ngxsee · read-only · " + printable(m.source)
	}
	return "ngxsee · read-only"
}

func (m Model) summaryLines(width int) []string {
	if m.report == nil {
		return []string{" " + styleDim.Render("reading "+truncateLeft(printable(m.path), max(width-10, 8))+"…")}
	}
	r := m.report
	warns, infos := 0, 0
	for _, n := range r.Notices {
		if n.Warn {
			warns++
		} else {
			infos++
		}
	}
	state := styleGood.Render("✓ nothing needs attention")
	switch {
	case warns > 0:
		state = styleWarn.Render("! " + plural(warns, "warning", "warnings"))
		if infos > 0 {
			state += styleDim.Render(fmt.Sprintf(" · %d more", infos))
		}
	case infos > 0:
		state = styleDim.Render("· " + plural(infos, "note", "notes"))
	}
	return []string{
		" " + styleBold.Render(truncateLeft(printable(r.Config.Main), max(width-2, 8))),
		" " + plural(len(r.Sites), "site", "sites") + styleDim.Render(" · ") + plural(len(r.Certs), "certificate", "certificates") + styleDim.Render(" · "+plural(len(r.Config.Files), "file", "files")),
		" " + state,
		" " + styleDim.Render("read "+r.At.Format("15:04:05")+" · every "+itoa(int(refreshEvery/time.Second))+"s"),
	}
}

func (m Model) listPanel(width, height int) string {
	title := "Sites"
	if len(m.rows) > 0 {
		title = fmt.Sprintf("Sites %d/%d", m.cursor+1, len(m.rows))
	}
	if m.attention {
		title += " · needs attention"
	}
	if m.filter != "" {
		title += " · /" + printable(m.filter)
	}
	inner := width - 2
	var lines []string
	if len(m.rows) == 0 {
		msg := "no sites"
		if m.report == nil {
			msg = "reading…"
		}
		if m.attention && m.report != nil && len(m.all) > 0 {
			msg = "✓ no site needs attention"
		}
		if m.filter != "" {
			msg = "nothing matches /" + printable(m.filter)
		}
		lines = []string{" " + styleDim.Render(msg)}
	}
	vis := max(height-2, 1)
	for i := m.top; i < min(m.top+vis, len(m.rows)); i++ {
		lines = append(lines, m.listLine(m.rows[i], inner, i == m.cursor))
	}
	return panel(title, lines, width, height, colBorder)
}

func (m Model) listLine(r row, inner int, selected bool) string {
	mark, st := "○", styleDim
	switch r.state {
	case healthOK:
		mark, st = "●", styleGood
	case healthSoon:
		mark, st = "●", styleWarn
	case healthBad:
		mark, st = "●", styleErr
	}
	right := ""
	switch {
	case r.cert != nil && r.cert.Err == "" && r.days < 0:
		right = "expired"
	case r.cert != nil && r.cert.Err == "":
		right = itoa(r.days) + "d"
	case r.cert != nil || r.state == healthBad:
		right = "no cert"
	default:
		right = portsOf(r.site)
	}
	name := printable(r.site.Name())
	if r.site.Kind == "stream" {
		name = "stream " + name
	}
	w := max(inner-3-lipgloss.Width(right)-1, 4)
	line := " " + st.Render(mark) + " " + pad(name, w, false) + " " + styleDim.Render(right)
	if selected {
		line = lipgloss.NewStyle().Background(colSelBg).Bold(true).Render(" " + mark + " " + pad(name, w, false) + " " + right + " ")
	}
	return line
}

func portsOf(s nginx.Site) string {
	var out []string
	seen := map[int]bool{}
	for _, l := range s.Listens {
		if l.Port > 0 && !seen[l.Port] {
			seen[l.Port] = true
			out = append(out, itoa(l.Port))
		}
	}
	return strings.Join(out, ",")
}

// ---- details -----------------------------------------------------------------

func field(label, value string) string {
	return " " + styleDim.Render(pad(label, 11, false)) + " " + value
}

func (m Model) selected() (row, bool) {
	if m.cursor < len(m.rows) {
		return m.rows[m.cursor], true
	}
	return row{}, false
}

func (m Model) detailsTitle() string {
	if r, ok := m.selected(); ok {
		return printable(r.site.Name())
	}
	return "Details"
}

func (m Model) detailLines(width int) []string {
	r, ok := m.selected()
	if !ok {
		return nil
	}
	s := r.site
	room := max(width-13, 8)
	var out []string
	add := func(label, value string) { out = append(out, field(label, truncate(printable(value), room))) }
	add("Names", orDash(strings.Join(s.Names, " ")))
	add("Listen", orDash(listens(s)))
	switch {
	case s.Redirect != "":
		add("Redirects", s.Redirect)
	case s.Root != "":
		add("Root", s.Root)
	}
	for i, b := range s.Backends {
		label := ""
		if i == 0 {
			label = "Backend"
		}
		add(label, b)
	}
	add("Config", filepath.Base(s.File)+":"+itoa(s.Line)+" ("+truncateLeft(filepath.Dir(s.File), max(room-len(filepath.Base(s.File))-8, 6))+")")
	if s.Locations > 0 {
		add("Locations", itoa(s.Locations))
	}
	for i, l := range s.Logs {
		label := ""
		if i == 0 {
			label = "Logs"
		}
		out = append(out, field(label, logText(l, room)))
	}
	switch {
	case r.cert == nil && s.HasSSL:
		out = append(out, field("Certificate", styleErr.Render("none: ssl is on but no ssl_certificate is set")))
	case r.cert == nil:
		out = append(out, field("Certificate", styleDim.Render("— (no TLS on this server)")))
	case r.cert.Err != "":
		out = append(out, field("Certificate", styleErr.Render(truncate(printable(r.cert.Err), room))))
		add("", r.cert.Path)
	default:
		c := r.cert
		st := styleGood
		switch r.state {
		case healthSoon:
			st = styleWarn
		case healthBad:
			st = styleErr
		}
		out = append(out, field("Certificate", st.Render(expiryText(c, m.report.At))))
		add("", "for "+strings.Join(c.DNSNames, " "))
		add("", "issued by "+orDash(c.Issuer))
		add("", c.Path)
	}
	return out
}

// logText is one log of a site: what it is, where, and what is known about it.
// A long path loses its beginning, so that the file name stays visible.
func logText(l nginx.Log, room int) string {
	note := ""
	switch l.State {
	case nginx.LogNoDir:
		note = " — directory missing"
	case nginx.LogNotYet:
		note = " (not created yet)"
	case nginx.LogUnknown:
		note = " (cannot check)"
	}
	where := truncateLeft(printable(l.Target), max(room-len(l.Kind)-1-lipgloss.Width(note), 8))
	text := l.Kind + " " + where
	if l.State == nginx.LogNoDir {
		return styleErr.Render(truncate(text+note, room))
	}
	return text + styleDim.Render(note)
}

func expiryText(c *nginx.Cert, now time.Time) string {
	d := c.DaysLeft(now)
	date := c.NotAfter.Local().Format("2006-01-02")
	switch {
	case d < 0:
		return "expired " + date + " (" + plural(-d, "day", "days") + " ago)"
	case d == 0:
		return "expires " + date + " (today)"
	}
	return "expires " + date + " (in " + plural(d, "day", "days") + ")"
}

func (m Model) detailsPanel(width, height int) string {
	return panel(m.detailsTitle(), m.detailLines(width-2), width, height, colBorder)
}

type extraPanel struct {
	title string
	lines []string
}

// rightColumn is the details and, below them, what needs attention and the
// certificates, as far as the height allows.
func (m Model) rightColumn(width, height int) string {
	lines := m.detailLines(width - 2)
	own := min(max(len(lines)+2, minDetails), height)
	free := height - own
	extras := []extraPanel{
		{"Needs attention", m.attentionLines(width-2, maxNotice)},
		{"Certificates · soonest first", m.certLines(width-2, 12)},
	}
	var shown []extraPanel
	var heights []int
	for _, e := range extras {
		want := len(e.lines) + 2
		switch {
		case free >= want:
		case free >= minExtra:
			want = free
		default:
			want = 0
		}
		if want == 0 {
			break
		}
		shown, heights, free = append(shown, e), append(heights, want), free-want
	}
	if len(shown) == 0 {
		return panel(m.detailsTitle(), lines, width, height, colBorder)
	}
	if free > 0 {
		heights[len(heights)-1] += free
	}
	parts := []string{panel(m.detailsTitle(), lines, width, own, colBorder)}
	for i, e := range shown {
		parts = append(parts, panel(e.title, e.lines, width, heights[i], colBorder))
	}
	return strings.Join(parts, "\n")
}

func (m Model) attentionLines(width, limit int) []string {
	if m.report == nil || m.err != nil {
		return nil
	}
	list := m.report.Notices
	if len(list) == 0 {
		return []string{" " + styleGood.Render("✓ nothing needs attention")}
	}
	var out []string
	for i, n := range list {
		if i == limit-1 && len(list) > limit {
			out = append(out, styleDim.Render(fmt.Sprintf(" … and %d more", len(list)-i)))
			break
		}
		mark, st := "· ", styleDim
		if n.Warn {
			mark, st = "! ", styleWarn
		}
		out = append(out, " "+st.Render(mark)+truncate(printable(n.Text), max(width-3, 4)))
	}
	return out
}

func (m Model) certLines(width, limit int) []string {
	if m.report == nil {
		return nil
	}
	if len(m.report.Certs) == 0 {
		return []string{styleDim.Render(" no certificates in use")}
	}
	var out []string
	for i, c := range m.report.Certs {
		if i == limit-1 && len(m.report.Certs) > limit {
			out = append(out, styleDim.Render(fmt.Sprintf(" … and %d more", len(m.report.Certs)-i)))
			break
		}
		name := c.Subject
		right, st := "", styleGood
		if c.Err != "" {
			name, right, st = filepath.Base(c.Path), "unreadable", styleErr
		} else {
			d := c.DaysLeft(m.report.At)
			right = itoa(d) + "d"
			if d < 0 {
				right = "expired"
			}
			switch {
			case d < nginx.WarnDays:
				st = styleErr
			case d < nginx.SoonDays:
				st = styleWarn
			}
		}
		w := max(width-2-len(right)-2, 6)
		out = append(out, " "+pad(printable(name), w, false)+" "+st.Render(pad(right, len(right), true)))
	}
	return out
}
