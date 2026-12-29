package components

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/commands"
)

func helpModalWidestRow(modal *HelpModal) int {
	widest := len(modal.LongestKey)
	for _, group := range modal.KeybindGroups {
		for _, bind := range group.Binds {
			if bind.Cmd == commands.GenerateSQL && !app.App.AIConfig().Enabled {
				continue
			}
			if row := len(modal.LongestKey) + 1 + len(bind.Description); row > widest {
				widest = row
			}
		}
	}
	return widest
}

func TestHelpModalFillsTheScreenWithoutCuttingDescriptions(t *testing.T) {
	previousPages := mainPages
	mainPages = tview.NewPages()
	t.Cleanup(func() { mainPages = previousPages })
	previousFocus := app.App.GetFocus()
	t.Cleanup(func() { app.App.SetFocus(previousFocus) })

	modal := NewHelpModal()
	mainPages.AddPage(pageNameHelp, modal, true, true)

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()

	widest := helpModalWidestRow(modal)
	for _, size := range [][2]int{{140, 45}, {120, 40}, {100, 30}} {
		width, height := size[0], size[1]
		screen.SetSize(width, height)
		screen.Clear()
		mainPages.SetRect(0, 0, width, height)
		mainPages.Draw(screen)

		x, y, w, h := modal.Table.GetRect()
		if w < widest+2 {
			t.Fatalf("help table too narrow at %dx%d: %d cols at %d,%d, need %d", width, height, w, x, y, widest+2)
		}
		if x < 0 || x+w > width || y < 0 || y+h > height {
			t.Fatalf("help table drawn outside the screen at %dx%d: %d,%d %dx%d", width, height, x, y, w, h)
		}
		if want := min(widest+2, width-8); w != want {
			t.Fatalf("help table width at %dx%d = %d, want %d", width, height, w, want)
		}
		if h >= height-2 || h < height/2 {
			t.Fatalf("help table height at %dx%d: %d rows of %d", width, height, h, height)
		}
		if text := simulationText(screen); strings.Contains(text, "…") {
			t.Fatalf("help descriptions truncated at %dx%d:\n%s", width, height, text)
		}
	}
}
