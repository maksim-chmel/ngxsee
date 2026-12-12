package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/maksim-chmel/ngxsee/internal/nginx"
)

// Status reads the configuration once and prints it, without the dashboard.
// It returns the number of warnings, and an error only when nothing could be
// read at all.
func Status(path string, asJSON bool, w io.Writer, source string, maps ...nginx.Mapping) (int, error) {
	load := func(p string, now time.Time) (*nginx.Report, error) { return LoadWith(p, maps, now) }
	return status(path, asJSON, w, source, load, time.Now())
}

func status(path string, asJSON bool, w io.Writer, source string, load func(string, time.Time) (*nginx.Report, error), now time.Time) (int, error) {
	rep, err := load(path, now)
	if err != nil {
		return 0, err
	}
	m := Model{path: path, report: rep}
	m.rebuild()
	if asJSON {
		err = writeJSON(w, rep, m.all, source)
	} else {
		err = writeTable(w, rep, m.all, source)
	}
	return warnings(rep), err
}

// warnings counts the lines of "needs attention" that are warnings, not notes.
func warnings(rep *nginx.Report) int {
	n := 0
	for _, x := range rep.Notices {
		if x.Warn {
			n++
		}
	}
	return n
}

func stateName(h health) string {
	switch h {
	case healthOK:
		return "ok"
	case healthSoon:
		return "soon"
	case healthBad:
		return "bad"
	}
	return "none"
}

func writeTable(w io.Writer, rep *nginx.Report, rows []row, source string) error {
	warns := warnings(rep)
	if source != "" {
		fmt.Fprintf(w, "Source:   %s\n", printable(source))
	}
	fmt.Fprintf(w, "Config:   %s\n", printable(rep.Config.Main))
	fmt.Fprintf(w, "Sites:    %d   Certificates: %d   Files read: %d\n", len(rep.Sites), len(rep.Certs), len(rep.Config.Files))
	fmt.Fprintf(w, "Attention: %s\n\n", plural(len(rep.Notices), "item", "items")+fmt.Sprintf(" (%d warnings)", warns))
	if len(rows) > 0 {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tLISTEN\tBACKEND / ROOT\tCERTIFICATE")
		for _, r := range rows {
			target := orDash(strings.Join(r.site.Backends, ", "))
			switch {
			case r.site.Redirect != "":
				target = "redirect " + r.site.Redirect
			case len(r.site.Backends) == 0 && r.site.Root != "":
				target = r.site.Root
			}
			certText := "-"
			switch {
			case r.cert != nil && r.cert.Err != "":
				certText = "unreadable"
			case r.cert != nil && r.days < 0:
				certText = "expired " + r.cert.NotAfter.Local().Format("2006-01-02")
			case r.cert != nil:
				certText = r.cert.NotAfter.Local().Format("2006-01-02") + " (" + itoa(r.days) + "d)"
			case r.site.HasSSL:
				certText = "missing"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", printable(r.site.Name()), printable(listens(r.site)), printable(target), certText)
		}
		tw.Flush()
		fmt.Fprintln(w)
	}
	if len(rep.Notices) == 0 {
		fmt.Fprintln(w, "Nothing needs attention.")
		return nil
	}
	fmt.Fprintln(w, "Needs attention:")
	for _, n := range rep.Notices {
		mark := "  - "
		if n.Warn {
			mark = "  ! "
		}
		fmt.Fprintln(w, mark+printable(n.Text))
	}
	return nil
}

type jsonSite struct {
	Name        string    `json:"name"`
	Kind        string    `json:"kind"`
	Names       []string  `json:"server_names"`
	Listen      []string  `json:"listen"`
	File        string    `json:"file"`
	Line        int       `json:"line"`
	Root        string    `json:"root,omitempty"`
	Redirect    string    `json:"redirect,omitempty"`
	Backends    []string  `json:"backends"`
	Certificate string    `json:"certificate,omitempty"`
	State       string    `json:"state"`
	DaysLeft    *int      `json:"days_left,omitempty"`
	Logs        []jsonLog `json:"logs"`
}

// jsonLog says whether a log file is there; its content is never read.
type jsonLog struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	State  string `json:"state"`
}

type jsonCert struct {
	Path     string   `json:"path"`
	Error    string   `json:"error,omitempty"`
	Subject  string   `json:"subject,omitempty"`
	Issuer   string   `json:"issuer,omitempty"`
	Names    []string `json:"dns_names,omitempty"`
	NotAfter string   `json:"not_after,omitempty"`
	DaysLeft *int     `json:"days_left,omitempty"`
}

type jsonNotice struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func writeJSON(w io.Writer, rep *nginx.Report, rows []row, source string) error {
	out := struct {
		Source       string       `json:"source,omitempty"`
		Config       string       `json:"config"`
		Files        int          `json:"files_read"`
		At           string       `json:"read_at"`
		Sites        []jsonSite   `json:"sites"`
		Certificates []jsonCert   `json:"certificates"`
		Attention    []jsonNotice `json:"attention"`
	}{
		Source: source, Config: rep.Config.Main, Files: len(rep.Config.Files), At: rep.At.UTC().Format(time.RFC3339),
		Sites: []jsonSite{}, Certificates: []jsonCert{}, Attention: []jsonNotice{},
	}
	for _, r := range rows {
		s := jsonSite{
			Name: r.site.Name(), Kind: r.site.Kind, Names: nonNil(r.site.Names), Listen: []string{},
			File: r.site.File, Line: r.site.Line, Root: r.site.Root, Redirect: r.site.Redirect,
			Backends: nonNil(r.site.Backends), State: stateName(r.state), Logs: []jsonLog{},
		}
		for _, l := range r.site.Logs {
			s.Logs = append(s.Logs, jsonLog{l.Kind, l.Target, l.State.String()})
		}
		for _, l := range r.site.Listens {
			s.Listen = append(s.Listen, l.Raw)
		}
		if r.cert != nil {
			s.Certificate = r.cert.Path
			if r.cert.Err == "" {
				d := r.days
				s.DaysLeft = &d
			}
		}
		out.Sites = append(out.Sites, s)
	}
	for _, c := range rep.Certs {
		j := jsonCert{Path: c.Path, Error: c.Err, Subject: c.Subject, Issuer: c.Issuer, Names: c.DNSNames}
		if c.Err == "" {
			d := c.DaysLeft(rep.At)
			j.DaysLeft = &d
			j.NotAfter = c.NotAfter.UTC().Format(time.RFC3339)
		}
		out.Certificates = append(out.Certificates, j)
	}
	for _, n := range rep.Notices {
		lvl := "info"
		if n.Warn {
			lvl = "warning"
		}
		out.Attention = append(out.Attention, jsonNotice{lvl, n.Text})
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}
