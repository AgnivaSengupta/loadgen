package tui

import (
	"fmt"
	"strings"

	"github.com/agniv/loadgen/internal/term"
)

type shortcut struct{ label, keys string }

type shortcutGroup struct {
	name  string
	items []shortcut
}

var shortcutGroups = []shortcutGroup{
	{"Essentials", []shortcut{
		{"Keyboard shortcuts", "?"},
		{"Run scenario", "r"},
		{"Save scenario", "s"},
		{"Save as", "S"},
		{"Validate", "v"},
		{"Quit", "ctrl+q"},
	}},
	{"Editor", []shortcut{
		{"Switch panel", "tab / shift+tab"},
		{"Move", "↑ ↓ / j k"},
		{"Edit or toggle", "enter"},
		{"Add request", "a"},
		{"Add flow", "f"},
		{"Duplicate", "c"},
		{"Delete", "d / del"},
		{"Weight ±5", "+ / -"},
		{"Quit", "q"},
	}},
	{"Forms", []shortcut{
		{"Next / previous field", "↑ ↓ / tab"},
		{"Change choice", "← →"},
		{"Save", "enter"},
		{"Cancel", "esc"},
		{"Clear field", "ctrl+u"},
	}},
	{"Running", []shortcut{
		{"±1 client or ±10 req/s", "↑ / ↓"},
		{"Load ±10%", "+ / -"},
		{"Pause / resume", "p"},
		{"Scroll table", "j / k"},
		{"Stop and show results", "q / esc"},
	}},
	{"Results", []shortcut{
		{"Save report", "s"},
		{"Run again", "r"},
		{"Edit scenario", "e / esc"},
		{"Scroll table", "j / k"},
		{"Quit", "q"},
	}},
	{"Templates", []shortcut{
		{"Random UUID", "{{uuid}}"},
		{"Sequence number", "{{seq}}"},
		{"Timestamp", "{{now}}"},
		{"Random int", "{{randInt 1 100}}"},
		{"Random string", "{{randString 8}}"},
		{"Pick one", "{{randChoice a b}}"},
		{"Variable, data, env", "{{var.X}} {{data.COL}} {{env.X}}"},
	}},
	{"Flow steps", []shortcut{
		{"In order", "login > checkout"},
		{"In parallel", "[cart, recs]"},
		{"Think time", "~200ms"},
		{"Extract a value", "login{token=$.access_token}"},
	}},
}

// helpPanel is a collapsible, searchable list of shortcutGroups.
type helpPanel struct {
	open      map[string]bool
	cur, off  int
	search    *input
	searching bool
}

type helpRow struct{ group, item int } // item -1 is the group header

// helpModal opens the shortcuts with the groups for the current screen expanded.
func (a *App) helpModal() *helpPanel {
	open := map[string]bool{"Essentials": true}
	switch {
	case a.scr == scrEditor:
		open["Editor"] = true
	case a.run != nil && a.run.rep == nil:
		open["Running"] = true
	default:
		open["Results"] = true
	}
	return &helpPanel{open: open, search: newInput("")}
}

func (m *helpPanel) rows() []helpRow {
	q := strings.ToLower(strings.TrimSpace(m.search.String()))
	var rows []helpRow
	for gi, g := range shortcutGroups {
		var items []helpRow
		for ii, it := range g.items {
			if q == "" || strings.Contains(strings.ToLower(g.name+" "+it.label+" "+it.keys), q) {
				items = append(items, helpRow{gi, ii})
			}
		}
		if len(items) == 0 {
			continue
		}
		rows = append(rows, helpRow{gi, -1})
		if q != "" || m.open[g.name] {
			rows = append(rows, items...)
		}
	}
	return rows
}

func (m *helpPanel) view(a *App) []string {
	w := min(max(64, a.w*2/5), a.w-4)
	h := max(a.h-2, 3)
	inner := w - 2
	rows := m.rows()
	visible := max(h-6, 1) // border 2, search, gap, gap, hints
	m.cur = max(0, min(m.cur, len(rows)-1))
	m.off = scrollWindow(m.cur, m.off, visible, len(rows))

	var search string
	switch {
	case m.searching:
		search = " " + st(cAccent, "/ ") + m.search.view(inner-4, true)
	case m.search.String() != "":
		search = " " + st(cAccent, "/ ") + st(cText, m.search.String())
	default:
		search = " " + st(cFaint, "/ to search")
	}
	body := []string{search, ""}
	for i := m.off; i < len(rows) && i < m.off+visible; i++ {
		r := rows[i]
		g := shortcutGroups[r.group]
		var line string
		if r.item < 0 {
			arrow := "▸"
			if m.open[g.name] || m.search.String() != "" {
				arrow = "▾"
			}
			line = " " + st(cDim, arrow) + " " + bold(g.name)
			if arrow == "▸" {
				line += dim(fmt.Sprintf(" (%d)", len(g.items)))
			}
		} else {
			it := g.items[r.item]
			kw := min(term.Width(it.keys), inner/2)
			line = "    " + term.Fit(st(cText, it.label), inner-kw-6) + " " + term.FitRight(dim(it.keys), kw) + " "
		}
		line = term.Fit(line, inner)
		if i == m.cur && !m.searching {
			line = withBG(line, bgSel)
		}
		body = append(body, line)
	}
	if len(rows) == 0 {
		body = append(body, dim("    no matches"))
	}
	for len(body) < h-3 {
		body = append(body, "")
	}
	hint := keyHint("↑↓", "nav", "enter", "expand", "e", "all", "/", "search", "esc", "close")
	if m.searching {
		hint = keyHint("type", "to filter", "enter", "done", "esc", "clear")
	}
	body = append(body, " "+hint)
	return modalBox("Keyboard Shortcuts", body, w, h)
}

func (m *helpPanel) key(a *App, k term.Key) {
	if m.searching {
		switch k.Code {
		case term.KEsc:
			m.search, m.searching = newInput(""), false
		case term.KEnter, term.KDown, term.KTab:
			m.searching = false
		default:
			m.search.key(k)
			m.cur = 0
		}
		return
	}
	rows := m.rows()
	var r helpRow
	if len(rows) > 0 {
		r = rows[max(0, min(m.cur, len(rows)-1))]
	}
	name := shortcutGroups[r.group].name
	switch {
	case k.Is('/'):
		m.searching = true
	case k.Code == term.KEsc || k.Is('q') || k.Is('?'):
		if m.search.String() != "" {
			m.search, m.cur = newInput(""), 0
		} else {
			a.modal = nil
		}
	case k.Code == term.KUp || k.Is('k'):
		m.cur--
	case k.Code == term.KDown || k.Is('j'):
		m.cur++
	case k.Code == term.KHome || k.Is('g'):
		m.cur = 0
	case k.Code == term.KEnd || k.Is('G'):
		m.cur = len(rows) - 1
	case len(rows) == 0:
	case k.Code == term.KEnter || k.Is(' '):
		if r.item < 0 {
			m.open[name] = !m.open[name]
		}
	case k.Code == term.KRight || k.Is('l'):
		m.open[name] = true
	case k.Code == term.KLeft || k.Is('h'):
		m.open[name] = false
		for m.cur > 0 && rows[m.cur].item >= 0 { // jump to the group header
			m.cur--
		}
	case k.Is('e'):
		all := true
		for _, g := range shortcutGroups {
			all = all && m.open[g.name]
		}
		for _, g := range shortcutGroups {
			m.open[g.name] = !all
		}
	}
	m.cur = max(0, min(m.cur, len(m.rows())-1))
}
