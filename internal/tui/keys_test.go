package tui

import (
	"testing"

	"github.com/agniv/loadgen/internal/term"
	tea "github.com/charmbracelet/bubbletea"
)

func TestKeysFromTea(t *testing.T) {
	cases := []struct {
		in   tea.KeyMsg
		want term.Key
	}{
		{tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'é'}}, term.Key{Code: term.KRune, Rune: 'é'}},
		{tea.KeyMsg{Type: tea.KeySpace}, term.Key{Code: term.KRune, Rune: ' '}},
		{tea.KeyMsg{Type: tea.KeyEnter}, term.Key{Code: term.KEnter}},
		{tea.KeyMsg{Type: tea.KeyTab}, term.Key{Code: term.KTab}},
		{tea.KeyMsg{Type: tea.KeyShiftTab}, term.Key{Code: term.KBackTab}},
		{tea.KeyMsg{Type: tea.KeyBackspace}, term.Key{Code: term.KBackspace}},
		{tea.KeyMsg{Type: tea.KeyEsc}, term.Key{Code: term.KEsc}},
		{tea.KeyMsg{Type: tea.KeyPgDown}, term.Key{Code: term.KPgDn}},
		{tea.KeyMsg{Type: tea.KeyCtrlS}, term.Key{Code: term.KCtrl, Rune: 's'}},
		{tea.KeyMsg{Type: tea.KeyCtrlC}, term.Key{Code: term.KCtrl, Rune: 'c'}},
	}
	for _, c := range cases {
		got := keysFromTea(c.in)
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%v: got %+v want %+v", c.in, got, c.want)
		}
	}
	if got := keysFromTea(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("ab")}); len(got) != 2 {
		t.Errorf("paste: got %+v", got)
	}
}
