package components

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/models"
)

func newSortedTestTable(direction string) *ResultsTable {
	rows := [][]string{{"id", "name"}, {"1", "alice"}, {"2", "bob"}}
	table := newMarkTestTable(rows)
	table.SetColumns([][]string{{"Field", "Type"}, {"id", "text"}, {"name", "text"}})
	table.SetPrimaryKeyColumnNames([]string{"id"})
	table.state.records = rows
	table.state.shownRecords = rows
	table.updateSortHeader("name", direction)
	return table
}

func TestSortHeaderShowsIndicatorButKeepsRawName(t *testing.T) {
	for direction, icon := range map[string]string{"ASC": "▲", "DESC": "▼"} {
		table := newSortedTestTable(direction)

		if got := table.GetCell(0, 1).Text; got != "name "+icon {
			t.Fatalf("%s: header text = %q, want indicator shown", direction, got)
		}
		if got := table.GetCell(0, 1).GetReference(); got != "name" {
			t.Fatalf("%s: header reference = %v, want %q", direction, got, "name")
		}
		if got := table.GetCell(0, 0).GetReference(); got != "id" {
			t.Fatalf("%s: unsorted header reference = %v, want %q", direction, got, "id")
		}
	}
}

func TestCopyRowsUsesUnescapedHeaderWithoutSort(t *testing.T) {
	table := newMarkTestTable([][]string{{"id", "na[red]me"}, {"1", "alice"}})
	table.GetCell(0, 1).SetText(tview.Escape("na[red]me"))

	out, err := table.formatCopyRows(1, "CSV")
	if err != nil {
		t.Fatal(err)
	}
	if want := "id,na[red]me\n1,alice\n"; out != want {
		t.Fatalf("CSV = %q, want %q", out, want)
	}
}

func TestCopyRowsIgnoresSortIndicator(t *testing.T) {
	table := newSortedTestTable("DESC")
	table.Menu = NewResultsTableMenu()
	table.state.tableName = "public.test"

	for _, format := range []string{"CSV", "Markdown", "JSON", "SQL"} {
		out, err := table.formatCopyRows(1, format)
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if strings.ContainsAny(out, "▲▼") {
			t.Fatalf("%s output contains sort indicator:\n%s", format, out)
		}
	}

	sqlOut, _ := table.formatCopyRows(1, "SQL")
	if !strings.Contains(sqlOut, `INSERT INTO "public"."test" ("id", "name") VALUES`) {
		t.Fatalf("SQL should list raw column names:\n%s", sqlOut)
	}
	csvOut, _ := table.formatCopyRows(1, "CSV")
	if !strings.HasPrefix(csvOut, "id,name\n") {
		t.Fatalf("CSV should start with raw column names:\n%s", csvOut)
	}
	jsonOut, _ := table.formatCopyRows(1, "JSON")
	if !strings.Contains(jsonOut, `"name": "alice"`) {
		t.Fatalf("JSON should key by raw column name:\n%s", jsonOut)
	}
}

func TestStartEditingCellUsesCleanHeaderName(t *testing.T) {
	table := newSortedTestTable("DESC")
	table.Page = tview.NewPages()
	table.StartEditingCell(1, 1, nil)

	_, item := table.Page.GetFrontPage()
	input, ok := item.(*tview.InputField)
	if !ok {
		t.Fatalf("editing page is %T, want *tview.InputField", item)
	}
	input.SetText("bob2")
	input.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)

	changes := *table.state.listOfDBChanges
	if len(changes) != 1 || len(changes[0].Values) != 1 {
		t.Fatalf("changes = %+v, want one cell update", changes)
	}
	if got := changes[0].Values[0].Column; got != "name" {
		t.Fatalf("edited column = %q, want %q", got, "name")
	}
}

func TestUpdateSidebarUsesCleanHeaderName(t *testing.T) {
	table := newSortedTestTable("DESC")
	table.Menu = NewResultsTableMenu()
	table.Sidebar = NewSidebar("sqlite", false)
	table.SidebarContainer = tview.NewFlex()
	table.Select(1, 0)
	*table.state.listOfDBChanges = []models.DBDMLChange{{
		PrimaryKeyInfo: []models.PrimaryKeyInfo{{Name: "id", Value: "1"}},
		Values:         []models.CellValue{{Column: "name", Value: "bob"}},
		Type:           models.DMLUpdateType,
	}}

	table.UpdateSidebar()

	if got := table.Sidebar.Flex.GetItemCount(); got != 2 {
		t.Fatalf("sidebar fields = %d, want 2", got)
	}
	for i, want := range []string{"id", "name"} {
		field, ok := table.Sidebar.Flex.GetItem(i).(*tview.TextArea)
		if !ok {
			t.Fatalf("sidebar item %d is %T, want *tview.TextArea", i, table.Sidebar.Flex.GetItem(i))
		}
		title := field.GetTitle()
		if !strings.HasPrefix(title, want+"[") || strings.ContainsAny(title, "▲▼") {
			t.Fatalf("sidebar field %d title = %q, want clean %q name", i, title, want)
		}
		pendingEdit := field.GetBackgroundColor() == app.Styles.TableChangeColor
		if pendingEdit != (want == "name") {
			t.Fatalf("sidebar field %d pendingEdit = %v, want %v", i, pendingEdit, want == "name")
		}
	}
}
