package tui

import (
	"testing"

	"github.com/agniv/loadgen/internal/term"
)

func typeKeys(a *App, s string) {
	for _, r := range s {
		a.key(term.Key{Code: term.KRune, Rune: r})
	}
}

func TestCtrlQExits(t *testing.T) {
	sc := testScenario(t, "http://127.0.0.1:1")
	a := &App{draft: sc, path: "t.json", w: 80, h: 24}
	a.key(term.Key{Code: term.KCtrl, Rune: 'q'})
	if !a.quit {
		t.Fatal("ctrl+q on a saved scenario should exit")
	}

	a = &App{draft: sc, dirty: true, w: 80, h: 24}
	a.modal = a.helpModal() // works even with a modal open
	a.key(term.Key{Code: term.KCtrl, Rune: 'q'})
	if a.quit || a.modal == nil {
		t.Fatal("unsaved changes should ask first")
	}
	a.key(term.Key{Code: term.KRune, Rune: 'y'})
	if !a.quit {
		t.Fatal("confirming should exit")
	}
}

func TestHelpSearch(t *testing.T) {
	a := &App{draft: testScenario(t, "http://x"), w: 100, h: 30}
	a.key(term.Key{Code: term.KRune, Rune: '?'})
	m, ok := a.modal.(*helpPanel)
	if !ok {
		t.Fatalf("? should open the shortcuts panel, got %T", a.modal)
	}
	collapsed := len(m.rows())
	typeKeys(a, "/pause")
	rows := m.rows()
	if len(rows) != 2 || shortcutGroups[rows[1].group].items[rows[1].item].label != "Pause / resume" {
		t.Fatalf("filter 'pause': %+v", rows)
	}
	a.key(term.Key{Code: term.KEsc}) // clears the search
	a.key(term.Key{Code: term.KRune, Rune: 'e'})
	if len(m.rows()) <= collapsed {
		t.Fatal("e should expand every group")
	}
	a.key(term.Key{Code: term.KEsc})
	if a.modal != nil {
		t.Fatal("esc should close the panel")
	}
}
