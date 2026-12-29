package components

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
)

type stubTabContent struct{}

func (stubTabContent) GetPrimitive() tview.Primitive { return tview.NewBox() }

func newTestTabbedPane(t *testing.T, names ...string) *TabbedPane {
	t.Helper()

	pane := NewTabbedPane()
	for _, name := range names {
		pane.AppendTab(name, stubTabContent{}, name)
	}
	return pane
}

func TestAlignHeaderToWidth(t *testing.T) {
	tests := []struct {
		name        string
		names       []string
		current     string
		width       int
		wantOffset  int
		wantHiddenL bool
		wantHiddenR bool
	}{
		{
			name:        "all tabs fit keeps the strip unscrolled",
			names:       []string{"users", "orders", "products"},
			current:     "products",
			width:       80,
			wantOffset:  0,
			wantHiddenL: false,
			wantHiddenR: false,
		},
		{
			name:        "current tab at the end scrolls left",
			names:       []string{"users", "orders", "products", "invoices", "sessions"},
			current:     "sessions",
			width:       36,
			wantOffset:  2,
			wantHiddenL: true,
			wantHiddenR: false,
		},
		{
			name:        "current tab in the middle scrolls right",
			names:       []string{"users", "orders", "products", "invoices", "sessions"},
			current:     "products",
			width:       36,
			wantOffset:  0,
			wantHiddenL: false,
			wantHiddenR: true,
		},
		{
			name:        "tab wider than the strip is still scrolled to it",
			names:       []string{"a-very-long-tab-name", "b"},
			current:     "a-very-long-tab-name",
			width:       10,
			wantOffset:  0,
			wantHiddenL: false,
			wantHiddenR: true,
		},
		{
			name:        "no width keeps the strip at the first column",
			names:       []string{"users", "orders"},
			current:     "orders",
			width:       0,
			wantOffset:  0,
			wantHiddenL: false,
			wantHiddenR: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pane := newTestTabbedPane(t, tt.names...)
			pane.SetCurrentTab(pane.GetTabByName(tt.current))

			pane.alignHeaderToWidth(tt.width)

			_, offset := pane.HeaderContainer.GetOffset()
			if offset != tt.wantOffset {
				t.Errorf("offset = %d, want %d", offset, tt.wantOffset)
			}
			if pane.headerHasHiddenLeft != tt.wantHiddenL {
				t.Errorf("hiddenLeft = %v, want %v", pane.headerHasHiddenLeft, tt.wantHiddenL)
			}
			if pane.headerHasHiddenRight != tt.wantHiddenR {
				t.Errorf("hiddenRight = %v, want %v", pane.headerHasHiddenRight, tt.wantHiddenR)
			}
		})
	}
}

func TestHeaderRightShift(t *testing.T) {
	tests := []struct {
		name      string
		names     []string
		current   string
		width     int
		wantShift int
	}{
		{
			name:      "scrolled to the last tab parks the strip at the right edge",
			names:     []string{"users", "orders", "products", "invoices", "sessions"},
			current:   "sessions",
			width:     36,
			wantShift: 3, // 36 - (11 + 11 + 11)
		},
		{
			name:      "exact fit leaves no shift",
			names:     []string{"users", "orders", "products", "invoices", "sessions"},
			current:   "sessions",
			width:     33,
			wantShift: 0,
		},
		{
			name:      "all tabs fit keeps the strip left-aligned",
			names:     []string{"users", "orders", "products", "invoices", "sessions"},
			current:   "sessions",
			width:     80,
			wantShift: 0,
		},
		{
			name:      "middle tab never shifts",
			names:     []string{"users", "orders", "products", "invoices", "sessions"},
			current:   "products",
			width:     36,
			wantShift: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pane := newTestTabbedPane(t, tt.names...)
			pane.SetCurrentTab(pane.GetTabByName(tt.current))

			pane.alignHeaderToWidth(tt.width)

			if pane.headerRightShift != tt.wantShift {
				t.Errorf("rightShift = %d, want %d", pane.headerRightShift, tt.wantShift)
			}
		})
	}
}

func TestNextAvailableReference(t *testing.T) {
	pane := newTestTabbedPane(t, "public.LookupList")

	if got := pane.NextAvailableReference("public.Organization"); got != "public.Organization" {
		t.Errorf("NextAvailableReference returned %q for a free reference, expected %q", got, "public.Organization")
	}

	second := pane.NextAvailableReference("public.LookupList")
	if second != "public.LookupList#2" {
		t.Errorf("NextAvailableReference returned %q, expected %q", second, "public.LookupList#2")
	}

	pane.AppendTab("public.LookupList", stubTabContent{}, second)

	third := pane.NextAvailableReference("public.LookupList")
	if third != "public.LookupList#3" {
		t.Errorf("NextAvailableReference returned %q, expected %q", third, "public.LookupList#3")
	}
}

func TestCanReuseTabForFilter(t *testing.T) {
	filtered := &ResultsTable{Filter: &ResultsTableFilter{currentFilter: "WHERE status = 'open'"}}
	unfiltered := &ResultsTable{Filter: &ResultsTableFilter{}}

	filteredTab := &Tab{Content: filtered}
	unfilteredTab := &Tab{Content: unfiltered}
	stubTab := &Tab{Content: stubTabContent{}}
	otherTab := &Tab{Content: stubTabContent{}}

	testCases := []struct {
		name     string
		tab      *Tab
		current  *Tab
		where    string
		expected bool
	}{
		{name: "current tab is never reused", tab: filteredTab, current: filteredTab, where: "WHERE id = '1'", expected: false},
		{name: "tab without a filter is reused", tab: unfilteredTab, current: otherTab, where: "WHERE id = '1'", expected: true},
		{name: "tab with a different filter is not reused", tab: filteredTab, current: otherTab, where: "WHERE id = '1'", expected: false},
		{name: "tab with the same filter is reused", tab: filteredTab, current: otherTab, where: " WHERE status = 'open' ", expected: true},
		{name: "non table content is reused", tab: stubTab, current: otherTab, where: "WHERE id = '1'", expected: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := canReuseTabForFilter(tc.tab, tc.current, tc.where); got != tc.expected {
				t.Errorf("canReuseTabForFilter returned %v, expected %v", got, tc.expected)
			}
		})
	}
}

func TestTabHeaderDimsInactiveTabsWithSeparators(t *testing.T) {
	screen := tcell.NewSimulationScreen("")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(screen.Fini)
	screen.SetSize(40, 1)

	pane := newTestTabbedPane(t, "jobs", "migrations", "passkeys")
	pane.HeaderContainer.SetRect(0, 0, 40, 1)
	pane.HeaderContainer.Draw(screen)

	row := updateScreenRow(screen, 0)
	wantPrefix := "  jobs · migrations   passkeys "
	if !strings.HasPrefix(row, wantPrefix) {
		t.Fatalf("tab row = %q, want prefix %q", row, wantPrefix)
	}
	if strings.Count(row, "·") != 1 {
		t.Fatalf("expected 1 separator (omitted adjacent to active tab), got %q", row)
	}

	_, _, inactiveStyle, _ := screen.GetContent(2, 0)
	inactiveFg, _, _ := inactiveStyle.Decompose()
	if inactiveFg != app.Styles.GraphicsColor {
		t.Errorf("inactive tab fg = %v, want %v", inactiveFg, app.Styles.GraphicsColor)
	}

	// Trailing gutter of the active pill should stay unhighlighted so the
	// pill remains symmetrical.
	_, _, activeGutterStyle, _ := screen.GetContent(31, 0)
	_, activeGutterBg, _ := activeGutterStyle.Decompose()
	if activeGutterBg != app.Styles.PrimitiveBackgroundColor {
		t.Errorf("active tab gutter bg = %v, want %v", activeGutterBg, app.Styles.PrimitiveBackgroundColor)
	}
}
