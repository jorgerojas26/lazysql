package app

import (
	"testing"

	"github.com/rivo/tview"
)

func TestFocusBordersUseSingleLineGlyphs(t *testing.T) {
	checks := []struct {
		name string
		got  rune
		want rune
	}{
		{"horizontal", tview.Borders.HorizontalFocus, tview.Borders.Horizontal},
		{"vertical", tview.Borders.VerticalFocus, tview.Borders.Vertical},
		{"top left", tview.Borders.TopLeftFocus, tview.Borders.TopLeft},
		{"top right", tview.Borders.TopRightFocus, tview.Borders.TopRight},
		{"bottom left", tview.Borders.BottomLeftFocus, tview.Borders.BottomLeft},
		{"bottom right", tview.Borders.BottomRightFocus, tview.Borders.BottomRight},
	}

	for _, tc := range checks {
		if tc.got != tc.want {
			t.Errorf("%s focus border rune = %q, want single-line %q", tc.name, tc.got, tc.want)
		}
	}
}
