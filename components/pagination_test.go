package components

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestPaginationRendersSingleLineWithRightTitle(t *testing.T) {
	screen := tcell.NewSimulationScreen("")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(screen.Fini)
	screen.SetSize(80, 1)

	pagination := NewPagination()
	pagination.SetPageInfo(10, false)
	pagination.SetTitle(tview.Escape(" Columns [V] "))
	pagination.SetRect(0, 0, 80, 1)
	pagination.Draw(screen)

	row := updateScreenRow(screen, 0)
	if !strings.Contains(row, "1-10") {
		t.Fatalf("pagination row missing row range: %q", row)
	}
	if !strings.HasSuffix(row, " Columns [V] ") {
		// Allow trailing padding column matching box inner margin.
		if !strings.HasSuffix(row, " Columns [V]  ") {
			t.Fatalf("pagination row missing right-aligned title: %q", row)
		}
	}
	if strings.ContainsRune(row, tview.Borders.Vertical) || strings.ContainsRune(row, tview.Borders.VerticalFocus) {
		t.Fatalf("pagination row should not draw vertical border lines: %q", row)
	}
}
