// Package tui is loadgen's interactive terminal UI: a scenario editor, a live
// dashboard with in-flight controls, and a results view.
package tui

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agniv/loadgen/internal/engine"
	"github.com/agniv/loadgen/internal/report"
	"github.com/agniv/loadgen/internal/scenario"
	"github.com/agniv/loadgen/internal/stats"
	"github.com/agniv/loadgen/internal/term"
	tea "github.com/charmbracelet/bubbletea"
	xterm "github.com/charmbracelet/x/term"
)

type screen int

const (
	scrEditor screen = iota
	scrRun
	scrResults
)

type modal interface {
	view(a *App) []string
	key(a *App, k term.Key)
}

type App struct {
	w, h  int
	path  string
	draft *scenario.Scenario
	dirty bool
	scr   screen
	ed    editor
	run   *runState
	modal modal
	quit  bool

	status    string
	statusErr bool
	statusAt  time.Time

	events  chan func()
	autoRun bool
}

type runState struct {
	eng      *engine.Engine
	sc       *scenario.Scenario
	cancel   context.CancelFunc
	started  time.Time
	stopping bool
	rep      *stats.Report
	tbl      int // table scroll offset
}

// Run starts the UI. path may be empty (unsaved new scenario). With autoRun the
// scenario starts immediately and the editor is one key away.
func Run(path string, sc *scenario.Scenario, autoRun bool) error {
	if !xterm.IsTerminal(os.Stdin.Fd()) || !xterm.IsTerminal(os.Stdout.Fd()) {
		return fmt.Errorf("the TUI needs an interactive terminal (stdin and stdout must be a TTY)")
	}
	a := &App{path: path, draft: sc, events: make(chan func(), 8), autoRun: autoRun}
	if path == "" {
		a.dirty = true
	} else if _, err := os.Stat(path); err != nil {
		a.dirty = true // new file, created on first save
	}
	_, err := tea.NewProgram(a, tea.WithAltScreen()).Run()
	if a.run != nil && a.run.cancel != nil {
		a.run.cancel()
	}
	return err
}

type tickMsg struct{}
type eventMsg func()

func tick() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

// waitEvent delivers callbacks from background goroutines (run finished) to Update.
func (a *App) waitEvent() tea.Msg { return eventMsg(<-a.events) }

func (a *App) Init() tea.Cmd {
	if a.autoRun {
		a.startRun()
	}
	return tea.Batch(tick(), a.waitEvent)
}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = m.Width, m.Height
	case tea.KeyMsg:
		for _, k := range keysFromTea(m) {
			a.key(k)
		}
	case eventMsg:
		m()
		cmd = a.waitEvent
	case tickMsg:
		cmd = tick()
	}
	if a.quit {
		return a, tea.Quit
	}
	return a, cmd
}

func (a *App) View() string {
	if a.w == 0 || a.h == 0 {
		return ""
	}
	return strings.Join(a.view(), "\n")
}

var teaKeys = map[tea.KeyType]term.Code{
	tea.KeyEnter: term.KEnter, tea.KeyTab: term.KTab, tea.KeyShiftTab: term.KBackTab,
	tea.KeyBackspace: term.KBackspace, tea.KeyCtrlH: term.KBackspace, tea.KeyDelete: term.KDelete,
	tea.KeyEsc: term.KEsc, tea.KeyUp: term.KUp, tea.KeyDown: term.KDown, tea.KeyLeft: term.KLeft,
	tea.KeyRight: term.KRight, tea.KeyHome: term.KHome, tea.KeyEnd: term.KEnd,
	tea.KeyPgUp: term.KPgUp, tea.KeyPgDown: term.KPgDn,
}

// keysFromTea maps Bubble Tea key events onto the term.Key values the screens handle.
func keysFromTea(m tea.KeyMsg) []term.Key {
	switch {
	case m.Type == tea.KeyRunes:
		keys := make([]term.Key, len(m.Runes))
		for i, r := range m.Runes {
			keys[i] = term.Key{Code: term.KRune, Rune: r}
		}
		return keys
	case m.Type == tea.KeySpace:
		return []term.Key{{Code: term.KRune, Rune: ' '}}
	case teaKeys[m.Type] != 0: // no entry maps to KRune (0)
		return []term.Key{{Code: teaKeys[m.Type]}}
	case m.Type >= tea.KeyCtrlA && m.Type <= tea.KeyCtrlZ:
		return []term.Key{{Code: term.KCtrl, Rune: rune('a' + m.Type - tea.KeyCtrlA)}}
	}
	return nil
}

func (a *App) setStatus(err bool, f string, args ...any) {
	a.status = fmt.Sprintf(f, args...)
	a.statusErr = err
	a.statusAt = time.Now()
}

func (a *App) key(k term.Key) {
	if k.IsCtrl('q') { // exit works from every screen, form and modal
		a.requestQuit()
		return
	}
	if a.modal != nil {
		a.modal.key(a, k)
		return
	}
	switch a.scr {
	case scrEditor:
		a.editorKey(k)
	case scrRun:
		a.runKey(k)
	case scrResults:
		a.resultsKey(k)
	}
}

func (a *App) view() []string {
	var lines []string
	switch a.scr {
	case scrEditor:
		lines = a.editorView()
	default:
		lines = a.dashView()
	}
	if len(lines) > a.h {
		lines = lines[:a.h]
	}
	for len(lines) < a.h {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = term.Fit(lines[i], a.w)
	}
	if a.modal != nil {
		lines = overlay(lines, a.modal.view(a), a.w, a.h)
	}
	return lines
}

// header renders the top bar: product, scenario, state on the right.
func (a *App) header(right string) string {
	name := a.draft.Name
	if name == "" {
		name = "untitled"
	}
	file := a.path
	if file == "" {
		file = "not saved yet"
	}
	sep := st(cFaint, " / ")
	left := st("1;"+cAccent, " ▲ loadgen") + sep + bold(name) + sep + dim(file)
	if a.dirty {
		left += st(cYellow, "  ● unsaved")
	}
	pad := a.w - term.Width(left) - term.Width(right) - 1
	if pad < 1 {
		return term.Fit(left, a.w)
	}
	return left + strings.Repeat(" ", pad) + right + " "
}

// footer returns the status line and the key-hint line.
func (a *App) footer(hints string) []string {
	status := ""
	if a.status != "" && time.Since(a.statusAt) < 6*time.Second {
		if a.statusErr {
			status = st(cRed, " ✖ "+a.status)
		} else {
			status = st(cGreen, " ✔ "+a.status)
		}
	}
	// the exit hint stays pinned right; other hints give way on narrow terminals
	right := keyHint("ctrl+q", "quit") + " "
	room := a.w - term.Width(right) - 3
	left := " " + hints
	if term.Width(left) > room {
		left = term.Truncate(left, max(room, 0))
	}
	pad := max(a.w-term.Width(left)-term.Width(right), 1)
	return []string{status, left + strings.Repeat(" ", pad) + right}
}

// ---- running ----------------------------------------------------------------

func isLocalHost(h string) bool {
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

func (a *App) startRun() {
	sc := a.draft.Clone()
	if err := sc.Normalize(); err != nil {
		a.scr = scrEditor
		a.modal = &messageModal{title: "Scenario has problems", lines: strings.Split(err.Error(), "\n"), isErr: true}
		return
	}
	eng, err := engine.New(sc)
	if err != nil {
		a.scr = scrEditor
		a.modal = &messageModal{title: "Scenario has problems", lines: []string{err.Error()}, isErr: true}
		return
	}
	var remote []string
	for _, h := range sc.TargetHosts() {
		if !isLocalHost(h) {
			remote = append(remote, h)
		}
	}
	begin := func() {
		ctx, cancel := context.WithCancel(context.Background())
		a.run = &runState{eng: eng, sc: sc, cancel: cancel, started: time.Now()}
		a.scr = scrRun
		rs := a.run
		go func() {
			rep := eng.Run(ctx)
			report.Check(rep, sc.Thresholds)
			a.events <- func() {
				rs.rep = rep
				if a.run == rs {
					a.scr = scrResults
					switch {
					case len(rep.Thresholds) > 0 && !rep.Passed:
						a.setStatus(true, "finished in %.1fs: thresholds failed", rep.DurationS)
					default:
						a.setStatus(false, "finished in %.1fs: %s requests", rep.DurationS, report.Int(rep.Requests))
					}
				}
			}
		}()
	}
	if len(remote) > 0 {
		a.modal = &confirmModal{
			title: "Non-local target",
			lines: []string{
				"This scenario targets " + bold(strings.Join(remote, ", ")) + ".",
				"Only load-test systems you own or are allowed to test.",
			},
			yes: "start", onYes: begin,
		}
		return
	}
	begin()
}

func (a *App) stopRun() {
	if a.run != nil && !a.run.stopping {
		a.run.stopping = true
		a.run.cancel()
		a.setStatus(false, "stopping: waiting for in-flight requests")
	}
}

func (a *App) saveScenario(path string) error {
	if err := a.draft.Save(path); err != nil {
		return err
	}
	a.path = path
	a.dirty = false
	a.setStatus(false, "saved %s", path)
	return nil
}

func (a *App) promptSave(after func()) {
	def := a.path
	if def == "" {
		def = sanitize(a.draft.Name) + ".json"
	}
	a.modal = &promptModal{
		title: "Save scenario as",
		in:    newInput(def),
		onOK: func(p string) error {
			if p == "" {
				return fmt.Errorf("enter a file name")
			}
			if err := a.saveScenario(p); err != nil {
				return err
			}
			if after != nil {
				after()
			}
			return nil
		},
	}
}

func (a *App) saveReport() {
	if a.run == nil || a.run.rep == nil {
		return
	}
	def := sanitize(a.run.sc.Name) + "-" + a.run.started.Format("20060102-150405") + ".json"
	if a.path != "" {
		def = filepath.Join(filepath.Dir(a.path), def)
	}
	rep := a.run.rep
	a.modal = &promptModal{
		title: "Save JSON report as",
		in:    newInput(def),
		onOK: func(p string) error {
			if err := report.WriteJSON(p, rep); err != nil {
				return err
			}
			a.setStatus(false, "report written to %s", p)
			return nil
		},
	}
}

func sanitize(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, s)
	if s == "" {
		return "scenario"
	}
	return s
}

func (a *App) requestQuit() {
	if a.run != nil && a.run.rep == nil {
		a.modal = &confirmModal{
			title: "Run in progress",
			lines: []string{"Stop the run and exit loadgen?"},
			yes:   "stop & exit", onYes: func() { a.stopRun(); a.quit = true },
		}
		return
	}
	if a.dirty {
		a.modal = &confirmModal{
			title: "Unsaved changes",
			lines: []string{"Quit without saving the scenario?"},
			yes:   "quit", onYes: func() { a.quit = true },
			alt: "s", altLabel: "save & quit", onAlt: func() {
				if a.path != "" {
					if err := a.saveScenario(a.path); err == nil {
						a.quit = true
					}
					return
				}
				a.promptSave(func() { a.quit = true })
			},
		}
		return
	}
	a.quit = true
}

// ---- modals -----------------------------------------------------------------

type messageModal struct {
	title string
	lines []string
	isErr bool
}

func (m *messageModal) view(a *App) []string {
	w := 20
	for _, l := range m.lines {
		w = max(w, term.Width(l)+4)
	}
	w = min(w, a.w-4)
	body := []string{""}
	for _, l := range m.lines {
		c := cText
		if m.isErr && strings.HasPrefix(strings.TrimSpace(l), "-") {
			c = cRed
		}
		body = append(body, " "+st(c, l))
	}
	body = append(body, "", " "+keyHint("enter", "close"))
	return modalBox(m.title, body, w, min(len(body)+2, a.h-2))
}

func (m *messageModal) key(a *App, k term.Key) {
	if k.Code == term.KEnter || k.Code == term.KEsc || k.Is('q') || k.Is(' ') {
		a.modal = nil
	}
}

type confirmModal struct {
	title    string
	lines    []string
	yes      string
	onYes    func()
	alt      string
	altLabel string
	onAlt    func()
}

func (m *confirmModal) view(a *App) []string {
	body := []string{""}
	w := 44
	for _, l := range m.lines {
		body = append(body, " "+l)
		w = max(w, term.Width(l)+4)
	}
	hints := []string{"y", m.yes}
	if m.alt != "" {
		hints = append(hints, m.alt, m.altLabel)
	}
	hints = append(hints, "esc", "cancel")
	body = append(body, "", " "+keyHint(hints...))
	return modalBox(m.title, body, min(w, a.w-4), len(body)+2)
}

func (m *confirmModal) key(a *App, k term.Key) {
	switch {
	case k.Is('y') || k.Is('Y') || k.Code == term.KEnter:
		a.modal = nil
		m.onYes()
	case m.alt != "" && k.Is(rune(m.alt[0])):
		a.modal = nil
		m.onAlt()
	case k.Code == term.KEsc || k.Is('n') || k.Is('N') || k.IsCtrl('c'):
		a.modal = nil
	}
}

type promptModal struct {
	title string
	in    *input
	err   string
	onOK  func(string) error
}

func (m *promptModal) view(a *App) []string {
	w := min(max(60, runeLen(m.in.String())+8), a.w-4)
	body := []string{"", " " + m.in.view(w-4, true), ""}
	if m.err != "" {
		body = append(body, " "+st(cRed, m.err), "")
	}
	body = append(body, " "+keyHint("enter", "ok", "esc", "cancel"))
	return modalBox(m.title, body, w, len(body)+2)
}

func (m *promptModal) key(a *App, k term.Key) {
	switch {
	case k.Code == term.KEnter:
		a.modal = nil
		if err := m.onOK(strings.TrimSpace(m.in.String())); err != nil {
			m.err = err.Error()
			if a.modal == nil {
				a.modal = m
			}
		}
	case k.Code == term.KEsc || k.IsCtrl('c'):
		a.modal = nil
	default:
		m.in.key(k)
	}
}
