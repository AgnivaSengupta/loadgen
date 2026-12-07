package term

import "testing"

func TestWidthAndTruncate(t *testing.T) {
	s := "\x1b[1;32mhello\x1b[0m world"
	if Width(s) != 11 {
		t.Fatalf("width %d", Width(s))
	}
	tr := Truncate(s, 7)
	if Width(tr) != 7 || tr != "\x1b[1;32mhello\x1b[0m …\x1b[0m" {
		t.Fatalf("truncate %q (%d)", tr, Width(tr))
	}
	if Width(Fit("ab", 5)) != 5 || Width(FitRight("abcdefg", 4)) != 4 || Width(Center("ab", 7)) != 7 {
		t.Fatal("fit helpers")
	}
	if Width("╭─▁█⣿│") != 6 {
		t.Fatal("box/braille chars should be 1 cell")
	}
}
