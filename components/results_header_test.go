package components

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/jorgerojas26/lazysql/app"
)

func TestResultsTableMenuKeepsSeparatorsDimmed(t *testing.T) {
	screen := tcell.NewSimulationScreen("")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(screen.Fini)
	screen.SetSize(90, 1)

	menu := NewResultsTableMenu()
	menu.SetSelectedOption(2)
	menu.SetRect(0, 0, 90, 1)
	menu.Draw(screen)

	row := updateScreenRow(screen, 0)
	pipeCol := strings.IndexRune(row, '|')
	if pipeCol < 0 {
		t.Fatalf("menu row missing separator: %q", row)
	}

	_, _, sepStyle, _ := screen.GetContent(pipeCol, 0)
	sepFg, _, _ := sepStyle.Decompose()
	if sepFg != app.Styles.GraphicsColor {
		t.Errorf("separator fg = %v, want %v", sepFg, app.Styles.GraphicsColor)
	}

	colIdx := strings.Index(row, "Columns [2]")
	if colIdx < 0 {
		t.Fatalf("menu row missing active section label: %q", row)
	}
	_, _, activeStyle, _ := screen.GetContent(colIdx, 0)
	activeFg, _, _ := activeStyle.Decompose()
	if activeFg != app.Styles.SecondaryTextColor {
		t.Errorf("active section fg = %v, want %v", activeFg, app.Styles.SecondaryTextColor)
	}
}

func TestResultsTableFilterUsesTintedBarAndDimPlaceholder(t *testing.T) {
	screen := tcell.NewSimulationScreen("")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(screen.Fini)
	screen.SetSize(80, 1)

	filter := NewResultsFilter()
	filter.Highlight()
	filter.SetRect(0, 0, 80, 1)
	filter.Draw(screen)

	row := updateScreenRow(screen, 0)
	placeholderCol := strings.Index(row, "Enter")
	if placeholderCol < 0 {
		t.Fatalf("filter row missing placeholder: %q", row)
	}

	for name, col := range map[string]int{"left margin": 0, "placeholder": placeholderCol, "right margin": 79} {
		_, _, style, _ := screen.GetContent(col, 0)
		fg, bg, attr := style.Decompose()
		if bg != app.Styles.EditorStatusBarBackgroundColor {
			t.Errorf("%s bg = %v, want %v", name, bg, app.Styles.EditorStatusBarBackgroundColor)
		}
		if name == "placeholder" {
			if fg != app.Styles.EditorStatusBarTextColor {
				t.Errorf("placeholder fg = %v, want %v", fg, app.Styles.EditorStatusBarTextColor)
			}
			if attr&tcell.AttrDim == 0 {
				t.Errorf("placeholder missing AttrDim, attrs = %v", attr)
			}
		}
	}
}
