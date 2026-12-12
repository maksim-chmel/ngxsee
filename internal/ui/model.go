// Package ui is the terminal screen of ngxsee. It only reads.
package ui

import (
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/maksim-chmel/ngxsee/internal/nginx"
)

const refreshEvery = 5 * time.Second

type sortMode int

const (
	sortFile sortMode = iota // the order nginx reads them
	sortName
	sortExpiry
	sortModes
)

func (s sortMode) String() string { return [...]string{"file order", "name", "expiry"}[s] }
func (s sortMode) next() sortMode { return (s + 1) % sortModes }

// row is one site in the list, with the facts the list needs.
type row struct {
	site  nginx.Site
	index int         // position in report.Sites
	cert  *nginx.Cert // the first certificate of the site, if it has one
	state health
	days  int
}

type health int

const (
	healthPlain health = iota // no TLS
	healthOK
	healthSoon
	healthBad
)

// Model is the whole screen.
type Model struct {
	source string // "docker: name" when the files come from a container
	path   string
	load   func(path string, now time.Time) (*nginx.Report, error)
	report *nginx.Report
	err    error

	all, rows []row
	cursor    int
	top       int

	filter    string
	attention bool // list only the sites that a line of "needs attention" is about
	searching bool
	sortBy    sortMode
	helping   bool
	helpTop   int
	note      string

	width, height int
	ready         bool
}

type loadedMsg struct {
	report *nginx.Report
	err    error
}
type tickMsg time.Time

// Load is the usual way to read a configuration.
func Load(path string, now time.Time) (*nginx.Report, error) { return LoadWith(path, nil, now) }

// LoadWith is Load with path mappings (see nginx.Mapping).
func LoadWith(path string, maps []nginx.Mapping, now time.Time) (*nginx.Report, error) {
	cfg, err := nginx.Load(path, maps...)
	if err != nil {
		return nil, err
	}
	return nginx.Inspect(cfg, now), nil
}

// New creates the screen for the configuration at path.
func New(path string, maps ...nginx.Mapping) Model {
	return Model{path: path, load: func(p string, now time.Time) (*nginx.Report, error) { return LoadWith(p, maps, now) }}
}

func (m Model) fetch() tea.Cmd {
	path, load := m.path, m.load
	return func() tea.Msg {
		r, err := load(path, time.Now())
		return loadedMsg{r, err}
	}
}

func tick() tea.Cmd {
	return tea.Tick(refreshEvery, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd { return tea.Batch(m.fetch(), tick()) }

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height, m.ready = msg.Width, msg.Height, true
		m.clamp()
	case tickMsg:
		return m, tea.Batch(m.fetch(), tick())
	case loadedMsg:
		m.apply(msg)
	case tea.KeyMsg:
		if m.ready && m.tooSmall() {
			if k := msg.String(); k == "q" || k == "ctrl+c" {
				return m, tea.Quit
			}
			return m, nil
		}
		switch {
		case m.searching:
			return m.searchKey(msg)
		case m.helping:
			return m.helpKey(msg)
		}
		return m.listKey(msg)
	}
	return m, nil
}

func (m Model) listKey(k tea.KeyMsg) (Model, tea.Cmd) {
	if m.note != "" {
		m.note = ""
	}
	switch k.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "?", "h":
		m.helping, m.helpTop = true, 0
	case "/":
		m.searching = true
	case "esc":
		if m.filter != "" || m.attention {
			m.filter, m.attention = "", false
			m.rebuild()
		}
	case "a":
		m.attention = !m.attention
		m.note = "showing all sites"
		if m.attention {
			m.note = "showing only sites that need attention (a shows all again)"
		}
		m.rebuild()
	case "s":
		m.sortBy = m.sortBy.next()
		m.note = "sort: " + m.sortBy.String()
		m.rebuild()
	case "r":
		m.note = "reading again…"
		return m, m.fetch()
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "pgup":
		m.move(-m.visibleRows())
	case "pgdown":
		m.move(m.visibleRows())
	case "home", "g":
		m.moveTo(0)
	case "end", "G":
		m.moveTo(len(m.rows) - 1)
	}
	return m, nil
}

func (m Model) searchKey(k tea.KeyMsg) (Model, tea.Cmd) {
	switch k.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.searching, m.filter = false, ""
	case "enter":
		m.searching = false
	case "backspace":
		if r := []rune(m.filter); len(r) > 0 {
			m.filter = string(r[:len(r)-1])
		}
	case "ctrl+u":
		m.filter = ""
	default:
		if k.Type == tea.KeyRunes || k.Type == tea.KeySpace {
			add := string(k.Runes)
			if k.Type == tea.KeySpace {
				add = " "
			}
			add = printable(add)
			if r := []rune(m.filter + add); len(r) <= 64 {
				m.filter = string(r)
			}
		}
	}
	m.rebuild()
	return m, nil
}

// apply takes in a reading and keeps the selection on the same site.
func (m *Model) apply(l loadedMsg) {
	if l.err != nil {
		m.err = l.err
		if m.note == "reading again…" {
			m.note = ""
		}
		return
	}
	m.err, m.report = nil, l.report
	if m.note == "reading again…" {
		m.note = "read " + l.report.At.Format("15:04:05")
	}
	m.rebuild()
}

func siteKey(s nginx.Site) string { return s.File + ":" + itoa(s.Line) + ":" + s.Name() }

func (m *Model) rebuild() {
	var keep string
	if m.cursor < len(m.rows) {
		keep = siteKey(m.rows[m.cursor].site)
	}
	m.all = nil
	if m.report != nil {
		certAt := map[int]*nginx.Cert{}
		for i := range m.report.Certs {
			for _, si := range m.report.Certs[i].Sites {
				if _, ok := certAt[si]; !ok {
					certAt[si] = &m.report.Certs[i]
				}
			}
		}
		for i, s := range m.report.Sites {
			r := row{site: s, index: i, cert: certAt[i]}
			r.state, r.days = m.healthOf(s, r.cert)
			m.all = append(m.all, r)
		}
	}
	sort.SliceStable(m.all, func(i, j int) bool {
		a, b := m.all[i], m.all[j]
		switch m.sortBy {
		case sortName:
			return strings.ToLower(a.site.Name()) < strings.ToLower(b.site.Name())
		case sortExpiry:
			if ga, gb := expiryGroup(a), expiryGroup(b); ga != gb {
				return ga < gb
			} else if ga == 1 && a.days != b.days {
				return a.days < b.days
			}
		}
		return a.index < b.index
	})
	m.rows = m.all
	if m.attention {
		m.rows = nil
		for _, r := range m.all {
			if m.report.Flagged[r.index] {
				m.rows = append(m.rows, r)
			}
		}
	}
	if q := strings.ToLower(strings.TrimSpace(m.filter)); q != "" {
		base := m.rows
		m.rows = nil
		for _, r := range base {
			hay := strings.ToLower(strings.Join(r.site.Names, " ") + " " + listens(r.site) + " " + strings.Join(r.site.Backends, " ") + " " + r.site.File + " " + r.site.Root)
			if strings.Contains(hay, q) {
				m.rows = append(m.rows, r)
			}
		}
	}
	m.cursor = 0
	for i, r := range m.rows {
		if siteKey(r.site) == keep {
			m.cursor = i
			break
		}
	}
	m.clamp()
}

// expiryGroup puts unreadable certificates first, then the others by date,
// then the sites without a certificate.
func expiryGroup(r row) int {
	switch {
	case r.cert == nil && r.state == healthBad: // ssl without a certificate
		return 0
	case r.cert == nil:
		return 2
	case r.cert.Err != "":
		return 0
	}
	return 1
}

func listens(s nginx.Site) string {
	var out []string
	for _, l := range s.Listens {
		out = append(out, l.Raw)
	}
	return strings.Join(out, ", ")
}

func (m Model) healthOf(s nginx.Site, c *nginx.Cert) (health, int) {
	if c == nil {
		if s.HasSSL {
			return healthBad, 0
		}
		return healthPlain, 0
	}
	if c.Err != "" {
		return healthBad, 0
	}
	d := c.DaysLeft(m.report.At)
	switch {
	case d < nginx.WarnDays:
		return healthBad, d
	case d < nginx.SoonDays:
		return healthSoon, d
	}
	return healthOK, d
}

func (m *Model) move(n int)   { m.moveTo(m.cursor + n) }
func (m *Model) moveTo(i int) { m.cursor = i; m.clamp() }

func (m *Model) clamp() {
	m.cursor = min(max(m.cursor, 0), max(len(m.rows)-1, 0))
	vis := max(m.visibleRows(), 1)
	if m.cursor < m.top {
		m.top = m.cursor
	}
	if m.cursor >= m.top+vis {
		m.top = m.cursor - vis + 1
	}
	m.top = min(max(m.top, 0), max(len(m.rows)-vis, 0))
}

// WithSource says where the files come from, for example "docker: web".
func (m Model) WithSource(s string) Model { m.source = s; return m }
