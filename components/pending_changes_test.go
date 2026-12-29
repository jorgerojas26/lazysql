package components

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/drivers"
	"github.com/jorgerojas26/lazysql/models"
)

// slowSQLite holds the records back while gate is set.
type slowSQLite struct {
	*drivers.SQLite
	gate chan struct{}
}

func (db *slowSQLite) GetRecords(ctx context.Context, database, table, where, sort string, offset, limit int) (drivers.PageResult, error) {
	if db.gate != nil {
		<-db.gate
	}
	return db.SQLite.GetRecords(ctx, database, table, where, sort, offset, limit)
}

// recordsScreen shows the table t of a real database and presses real keys.
type recordsScreen struct {
	t       *testing.T
	db      *slowSQLite
	table   *ResultsTable
	changes []models.DBDMLChange
}

func openRecordsScreen(t *testing.T, statements string) *recordsScreen {
	t.Helper()

	db := &drivers.SQLite{}
	if err := db.Connect(context.Background(), filepath.Join(t.TempDir(), "records.db")); err != nil {
		t.Fatal(err)
	}
	db.SetProvider(drivers.DriverSqlite)
	t.Cleanup(func() { _ = db.Connection.Close() })
	if _, err := db.Connection.Exec(statements); err != nil {
		t.Fatal(err)
	}

	screen := &recordsScreen{t: t, db: &slowSQLite{SQLite: db}}
	screen.table = NewResultsTable(&screen.changes, NewTree("main", screen.db, nil), screen.db, nil, t.Name(), "", false).WithFilter()
	screen.table.SetDatabaseName("main")
	screen.table.SetTableName("t")

	previousPages := mainPages
	mainPages = tview.NewPages()
	mainPages.AddPage("records", screen.table.Page, true, true)
	stopApp := startRefreshApplication(t, screen.table)
	t.Cleanup(func() {
		stopApp()
		mainPages = previousPages
	})

	App.QueueUpdate(func() {
		App.SetFocus(screen.table)
		screen.table.FetchRecords(nil, nil)
	})
	screen.waitForRecords()

	return screen
}

func (screen *recordsScreen) waitFor(what string, condition func() bool) {
	screen.t.Helper()

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		ready := false
		App.QueueUpdate(func() { ready = condition() })
		if ready {
			return
		}
	}
	screen.t.Fatalf("timed out waiting for %s", what)
}

func (screen *recordsScreen) waitForRecords() {
	screen.t.Helper()

	screen.waitFor("the records", func() bool {
		return !screen.table.GetIsLoading() &&
			screen.table.GetMetadataState(MetadataPrimaryKeys) == MetadataReady && screen.table.GetMetadataState(MetadataColumns) == MetadataReady
	})
}

// press takes names of keys and text, separated by spaces.
func (screen *recordsScreen) press(keys string) {
	for _, key := range strings.Fields(keys) {
		events := []*tcell.EventKey{}
		switch key {
		case "Enter":
			events = append(events, tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
		case "Clear":
			events = append(events, tcell.NewEventKey(tcell.KeyCtrlU, 0, tcell.ModNone))
		default:
			for _, character := range key {
				events = append(events, tcell.NewEventKey(tcell.KeyRune, character, tcell.ModNone))
			}
		}
		for _, event := range events {
			App.QueueUpdate(func() {
				mainPages.InputHandler()(event, func(p tview.Primitive) { App.SetFocus(p) })
			})
		}
	}
}

func (screen *recordsScreen) selectCell(row, column int) {
	App.QueueUpdate(func() { screen.table.Select(row, column) })
}

func (screen *recordsScreen) looksDeleted(row int) (deleted bool) {
	App.QueueUpdate(func() { deleted = screen.table.GetCell(row, 0).BackgroundColor == app.Styles.TableDeleteColor })
	return
}

func (screen *recordsScreen) save() string {
	screen.t.Helper()

	if err := screen.db.ExecutePendingChanges(context.Background(), screen.changes); err != nil {
		screen.t.Fatal(err)
	}
	page, err := screen.db.SQLite.GetRecords(context.Background(), "main", "t", "", "", 0, 100)
	if err != nil {
		screen.t.Fatal(err)
	}
	rows := []string{}
	for _, row := range page.Rows[1:] {
		rows = append(rows, strings.Join(row, " "))
	}
	return strings.Join(rows, ", ")
}

func TestChangesHitTheRowOnTheScreen(t *testing.T) {
	const (
		people    = "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO t VALUES (1, 'Ada'), (2, 'Bob'), (3, 'Cy'), (4, 'Di')"
		composite = "CREATE TABLE t (a INTEGER, b INTEGER, name TEXT, PRIMARY KEY (a, b)); INSERT INTO t VALUES (1, 1, 'Ada'), (1, 2, 'Bob'), (2, 1, 'Cy')"
		noKey     = "CREATE TABLE t (a INTEGER, b TEXT); INSERT INTO t VALUES (1, 'x'), (1, 'y'), (2, 'z')"
		generated = "CREATE TABLE t (a INTEGER, g INTEGER AS (a * 10), b TEXT); INSERT INTO t (a, b) VALUES (1, 'x'), (2, 'y')"
	)

	type step struct {
		row, column int
		keys        string
	}

	for name, test := range map[string]struct {
		statements string
		steps      []step
		want       string
	}{
		"delete below a copy":            {people, []step{{1, 0, "O Clear 9 Enter"}, {3, 0, "d"}}, "1 Ada, 3 Cy, 4 Di, 9 Ada"},
		"edit below two copies":          {people, []step{{1, 0, "O Clear 9 Enter"}, {3, 0, "O Clear 8 Enter"}, {5, 1, "c Clear new Enter"}}, "1 Ada, 2 Bob, 3 new, 4 Di, 8 Bob, 9 Ada"},
		"remove a copy, then delete":     {people, []step{{1, 0, "O Clear 9 Enter"}, {2, 0, "d"}, {2, 0, "d"}}, "1 Ada, 3 Cy, 4 Di"},
		"delete below a copy, composite": {composite, []step{{1, 0, "O Clear 9 Enter"}, {4, 0, "d"}}, "1 1 Ada, 1 2 Bob, 9 1 Ada"},
		"same place after sorting":       {people, []step{{1, 1, "c Clear X Enter K"}, {1, 1, "J"}, {1, 1, "c Clear Y Enter"}}, "1 X, 2 Bob, 3 Cy, 4 Y"},
		"key, then other cells":          {composite, []step{{2, 2, "c Clear X Enter"}, {2, 0, "c Clear 7 Enter"}, {2, 1, "c Clear 8 Enter"}, {2, 2, "c Clear Y Enter"}}, "1 1 Ada, 7 8 Y, 2 1 Cy"},
		"old key goes to another row":    {people, []step{{2, 0, "c Clear 7 Enter"}, {1, 0, "c Clear 2 Enter"}, {2, 1, "c Clear X Enter"}, {1, 0, "d"}}, "3 Cy, 4 Di, 7 X"},
		"no key, edit and delete":        {noKey, []step{{1, 1, "c Clear y Enter d"}}, "1 y, 2 z"},
		"no key, edit twice":             {noKey, []step{{1, 1, "c Clear y Enter"}, {1, 0, "c Clear 5 Enter"}}, "5 y, 1 y, 2 z"},
		"no key, edit, delete, undo":     {noKey, []step{{1, 1, "c Clear q Enter d d"}}, "1 q, 1 y, 2 z"},
		"no key, equal to a deleted row": {noKey, []step{{1, 1, "c Clear y Enter"}, {2, 0, "d"}}, "1 y, 2 z"},
		"no key, copy and delete":        {noKey, []step{{1, 0, "O Enter"}, {1, 0, "d"}}, "1 y, 2 z, 1 x"},
		"no key, two rows can not swap":  {noKey, []step{{1, 1, "c Clear y Enter"}, {2, 1, "c Clear x Enter"}}, "1 y, 1 y, 2 z"},
		"generated column, delete twice": {generated, []step{{2, 0, "d d"}}, "1 10 x, 2 20 y"},
		"generated column, last cell":    {generated, []step{{2, 2, "C n"}}, "1 10 x, 2 20 NULL&"},
		"columns are not records":        {people, []step{{1, 0, "2"}, {2, 0, "C n"}}, "1 Ada, 2 Bob, 3 Cy, 4 Di"},
		"edit of a deleted row":          {people, []step{{2, 0, "d"}, {2, 1, "c Clear X Enter"}}, "1 Ada, 3 Cy, 4 Di"},
		"append, copy and edit below":    {people, []step{{1, 0, "o Clear 9 Enter"}, {1, 0, "O Clear 8 Enter"}, {5, 1, "c Clear Z Enter"}}, "1 Ada, 2 Bob, 3 Cy, 4 Z, 8 Ada, 9 NULL&"},
	} {
		t.Run(name, func(t *testing.T) {
			screen := openRecordsScreen(t, test.statements)
			for _, step := range test.steps {
				screen.selectCell(step.row, step.column)
				screen.press(step.keys)
				screen.waitForRecords()
			}
			if got := screen.save(); got != test.want {
				t.Errorf("saved %q, want %q", got, test.want)
			}
		})
	}
}

func TestDeletedRowKeepsItsColor(t *testing.T) {
	screen := openRecordsScreen(t, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO t VALUES (1, 'Ada'), (2, 'Bob'), (3, 'Cy')")
	screen.selectCell(2, 0)
	screen.press("d")

	// The records arrive when the columns are already selected in the menu.
	gate := make(chan struct{})
	screen.db.gate = gate
	screen.press("R 2")
	close(gate)
	screen.waitForRecords()
	if !screen.looksDeleted(2) || screen.looksDeleted(1) || screen.looksDeleted(3) {
		t.Error("only the row in the middle is deleted")
	}

	screen.press("1 J")
	screen.waitForRecords()
	screen.selectCell(1, 0)
	screen.press("O Clear 9 Enter")
	for row, want := range map[int]bool{1: false, 2: false, 3: true, 4: false} {
		if got := screen.looksDeleted(row); got != want {
			t.Errorf("row %d looks deleted: %v, want %v", row, got, want)
		}
	}
}

func TestRecordsLoadedWhileEditing(t *testing.T) {
	const people = "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO t VALUES (1, 'Ada'), (2, 'Bob'), (3, 'Cy')"

	for name, test := range map[string]struct{ start, finish, failure, want string }{
		"same row":    {"R c", "Clear X Enter", "", "1 Ada, 2 Bob, 3 X"},
		"another row": {"J c", "Clear X Enter", "the rows were loaded again", "1 Ada, 2 Bob, 3 Cy"},
		"sidebar":     {"S R s j C", "n", "", "1 Ada, 2 Bob, 3 NULL&"},
	} {
		t.Run(name, func(t *testing.T) {
			screen := openRecordsScreen(t, people)
			screen.selectCell(3, 1)

			gate := make(chan struct{})
			screen.db.gate = gate
			screen.press(test.start)
			close(gate)
			screen.waitForRecords()
			screen.press(test.finish)
			screen.waitFor("the change", func() bool { return len(screen.changes) > 0 || screen.table.state.error != "" })

			if got := screen.table.state.error; !strings.HasPrefix(got, test.failure) || (got != "") != (test.failure != "") {
				t.Errorf("error is %q, want %q", got, test.failure)
			}
			if got := screen.save(); got != test.want {
				t.Errorf("saved %q, want %q", got, test.want)
			}
		})
	}
}

func TestSidebarEditsSortedColumn(t *testing.T) {
	screen := openRecordsScreen(t, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO t VALUES (1, 'Ada'), (2, 'Bob')")
	screen.selectCell(1, 1)
	screen.press("J")
	screen.waitForRecords()
	screen.press("S")

	for _, text := range []string{"Bob1", "Bob12"} {
		screen.press("s j c " + text[len(text)-1:] + " Enter")
		screen.waitFor(text, func() bool { return len(screen.changes) > 0 && screen.changes[0].Values[0].Value == text })
		App.QueueUpdate(func() { App.SetFocus(screen.table) })
	}
	if got := screen.save(); got != "1 Ada, 2 Bob12" {
		t.Errorf("saved %q", got)
	}
}

func TestRecordsStayInTheirDatabase(t *testing.T) {
	screen := openRecordsScreen(t, "CREATE TABLE t (id INTEGER PRIMARY KEY)")

	// A channel without a buffer: the first event is handled when the second one is taken.
	screen.table.Tree.SetSelectedDatabase("other")
	screen.table.Tree.SetSelectedDatabase("other")
	if got := screen.table.GetDatabaseName(); got != "main" {
		t.Errorf("the table is now in the database %q", got)
	}
}

func TestRowsWithoutKeyGiveClearError(t *testing.T) {
	const (
		people    = "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO t VALUES (1, 'Ada'), (2, 'Bob')"
		withNull  = "CREATE TABLE t (a INTEGER, b TEXT); INSERT INTO t VALUES (1, 'x'), (1, NULL), (2, 'z')"
		withEmpty = "CREATE TABLE t (a INTEGER, b TEXT); INSERT INTO t VALUES (1, ''), (2, 'z')"
	)

	for name, test := range map[string]struct {
		statements string
		prepare    func(*recordsScreen)
		failure    string
		want       string
	}{
		"null in key column": {
			withNull,
			func(screen *recordsScreen) { screen.selectCell(2, 1) },
			`key column "b"`,
			"1 x, 1 NULL&, 2 z",
		},
		"empty string in key column": {
			withEmpty,
			func(screen *recordsScreen) { screen.selectCell(1, 1) },
			`key column "b"`,
			"1 EMPTY&, 2 z",
		},
		"key column is not in the records": {
			people,
			func(screen *recordsScreen) {
				App.QueueUpdate(func() { screen.table.state.primaryKeyColumnNames = []string{"hidden"} })
				screen.selectCell(1, 1)
			},
			`key column "hidden"`,
			"1 Ada, 2 Bob",
		},
		"rows are loading": {
			people,
			func(screen *recordsScreen) {
				App.QueueUpdate(func() {
					screen.table.state.shownRecords = nil
					screen.table.SetLoading(true)
				})
				screen.selectCell(1, 1)
			},
			"rows are loading",
			"1 Ada, 2 Bob",
		},
		"rows are not loaded": {
			people,
			func(screen *recordsScreen) {
				App.QueueUpdate(func() {
					screen.table.state.shownRecords = nil
					screen.table.SetLoading(false)
				})
				screen.selectCell(1, 1)
			},
			"rows are not loaded",
			"1 Ada, 2 Bob",
		},
	} {
		t.Run(name, func(t *testing.T) {
			screen := openRecordsScreen(t, test.statements)
			test.prepare(screen)
			screen.press("c Clear q Enter")
			screen.waitFor("the error", func() bool { return screen.table.state.error != "" })

			if got := screen.table.state.error; !strings.Contains(got, test.failure) {
				t.Errorf("error is %q, want it to mention %q", got, test.failure)
			}
			if got := screen.save(); got != test.want {
				t.Errorf("saved %q, want %q", got, test.want)
			}
		})
	}
}

func TestAddInsertedRowsSkipsOtherDatabases(t *testing.T) {
	screen := openRecordsScreen(t, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO t VALUES (1, 'Ada'), (2, 'Bob')")
	screen.changes = append(screen.changes,
		models.DBDMLChange{
			Type:           models.DMLInsertType,
			Database:       "other",
			Table:          "t",
			PrimaryKeyInfo: []models.PrimaryKeyInfo{{Value: "other"}},
			Values:         []models.CellValue{{Column: "id", Value: "9"}, {Column: "name", Value: "Other"}},
		},
		models.DBDMLChange{
			Type:           models.DMLInsertType,
			Database:       "main",
			Table:          "t",
			PrimaryKeyInfo: []models.PrimaryKeyInfo{{Value: "mine"}},
			Values:         []models.CellValue{{Column: "id", Value: "8"}, {Column: "name", Value: "Mine"}},
		},
	)

	screen.press("1")

	var rowCount int
	var firstCell string
	App.QueueUpdate(func() {
		rowCount = screen.table.GetRowCount()
		firstCell = screen.table.GetCell(3, 0).Text
	})
	if rowCount != 4 || firstCell != "8" {
		t.Errorf("row count %d, first cell %q; want 4 rows with the inserted row at 3", rowCount, firstCell)
	}
}

func TestAddInsertedRowsAcceptsNonStringReferences(t *testing.T) {
	screen := openRecordsScreen(t, "CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO t VALUES (1, 'Ada')")
	screen.changes = append(screen.changes, models.DBDMLChange{
		Type:           models.DMLInsertType,
		Database:       "main",
		Table:          "t",
		PrimaryKeyInfo: []models.PrimaryKeyInfo{{Value: 123}},
		Values:         []models.CellValue{{Column: "id", Value: "8"}, {Column: "name", Value: "Mine"}},
	})

	screen.press("1")

	var rowCount int
	var firstCell string
	App.QueueUpdate(func() {
		rowCount = screen.table.GetRowCount()
		firstCell = screen.table.GetCell(2, 0).Text
	})
	if rowCount != 3 || firstCell != "8" {
		t.Errorf("row count %d, first cell %q; want 3 rows with the inserted row at 2", rowCount, firstCell)
	}
}
