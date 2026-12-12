package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// The help screen only shows text. It opens with ? or h, closes with esc, ?, h,
// q or Enter, and every other key is ignored while it is open.

type helpEntry struct{ key, text string }

type helpSection struct {
	title   string
	entries []helpEntry
	note    string
}

func helpSections() []helpSection {
	return []helpSection{
		{title: "Keys", entries: []helpEntry{
			{"↑ ↓  j k", "select a site"},
			{"PgUp PgDn", "page up and down"},
			{"g  G", "first and last site"},
			{"/", "search by name, address, backend or file (Enter keeps it, Esc clears it)"},
			{"a", "show only the sites that need attention (a again shows all; Esc clears this and the search)"},
			{"s", "change the order: file order, name, expiry"},
			{"r", "read the files again now"},
			{"? h", "this help"},
			{"q", "quit"},
		}},
		{title: "Read-only", note: "ngxsee only opens and reads files. It writes nothing, does not run nginx, does not talk to nginx and makes no network connections. Only when started with -d does it run docker ps and docker inspect, to find where a container's files are on this machine. It does not check whether nginx is running or whether it accepts the configuration: nginx -t is still the judge of that."},
		{title: "The dot in front of a site", entries: []helpEntry{
			{"● green", "certificate valid for 30 days or more"},
			{"● yellow", "expires in less than 30 days"},
			{"● red", "expires in less than 14 days, is expired, cannot be read, or is missing"},
			{"○ grey", "no TLS on this server"},
		}},
		{title: "Panels", entries: []helpEntry{
			{"Sites", "every server block that nginx reads, in the order it reads them"},
			{"Details", "names, ports, where the traffic goes, which file, the logs (only whether the file and its directory exist, never what is in them), the certificate"},
			{"Needs attention", "certificates that expire, cannot be read or do not cover the name; two servers with the same name; files in sites-available that are not enabled; a directory for log files that does not exist; parts of the configuration that could not be read"},
			{"Certificates", "the certificates in use, the one that expires first on top"},
		}},
		{title: "Good to know", note: "The configuration is read from the main file you give (default /etc/nginx/nginx.conf) and every file it includes. Paths with variables are not followed. Certificate files are often readable only by root: run it with sudo to see them."},
	}
}

func helpLines(width int) []string {
	const keyW = 16
	var out []string
	for i, sec := range helpSections() {
		if i > 0 {
			out = append(out, "")
		}
		out = append(out, " "+styleTitle.Render(sec.title))
		if sec.note != "" {
			for _, l := range wrapWords(sec.note, max(width-2, 10)) {
				out = append(out, "  "+l)
			}
			continue
		}
		for _, e := range sec.entries {
			for j, l := range wrapWords(e.text, max(width-keyW-3, 10)) {
				k := strings.Repeat(" ", keyW)
				if j == 0 {
					k = styleBold.Render(pad(e.key, keyW, false))
				}
				out = append(out, "  "+k+" "+styleDim.Render(l))
			}
		}
	}
	return out
}

func (m Model) helpView(width, height int) string {
	lines := helpLines(width - 4)
	room := max(height-2, 1)
	top := min(max(m.helpTop, 0), max(len(lines)-room, 0))
	title := "Help"
	if len(lines) > room {
		title += " · ↑↓ scroll"
	}
	return panel(title+" · esc closes", lines[top:min(top+room, len(lines))], width, height, colBorder)
}

func (m Model) helpKey(k tea.KeyMsg) (Model, tea.Cmd) {
	page := max(m.bodyHeight()-3, 1)
	switch k.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "?", "h", "q", "enter":
		m.helping, m.helpTop = false, 0
	case "up", "k":
		m.helpTop--
	case "down", "j":
		m.helpTop++
	case "pgup":
		m.helpTop -= page
	case "pgdown":
		m.helpTop += page
	case "home", "g":
		m.helpTop = 0
	case "end", "G":
		m.helpTop = 1 << 20
	}
	m.helpTop = min(max(m.helpTop, 0), max(len(helpLines(max(m.width-4, 10)))-max(m.bodyHeight()-2, 1), 0))
	return m, nil
}
