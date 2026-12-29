package components

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/drivers"
	"github.com/jorgerojas26/lazysql/models"
)

func newDuplicateRowTable(columns []string, row []string) *ResultsTable {
	table := newRefreshCallTable(newRefreshCallDriver())
	table.Page = tview.NewPages()

	fields := [][]string{{"Field"}}
	for _, column := range columns {
		fields = append(fields, []string{column})
	}
	table.SetColumns(fields)
	table.SetPrimaryKeyColumnNames(columns[:1])
	table.SetRecords([][]string{columns, row})
	table.Select(1, 0)

	return table
}

func duplicatedValues(t *testing.T, table *ResultsTable) []models.CellValue {
	t.Helper()

	changes := *table.state.listOfDBChanges
	insert := changes[len(changes)-1]
	if insert.Type != models.DMLInsertType {
		t.Fatalf("last change is %v, want an insert", insert.Type)
	}
	if len(insert.PrimaryKeyInfo) == 0 {
		t.Fatal("duplicated insert has no row identifier")
	}

	newRowIndex := -1
	for row := 1; row < table.GetRowCount(); row++ {
		cell := table.GetCell(row, 0)
		if cell != nil && cell.GetReference() == insert.PrimaryKeyInfo[0].Value {
			newRowIndex = row
			break
		}
	}
	if newRowIndex < 0 {
		t.Fatalf("duplicated row %v is not shown", insert.PrimaryKeyInfo[0].Value)
	}

	values := make([]models.CellValue, len(insert.Values))
	for i, value := range insert.Values {
		if value.TableRowIndex != newRowIndex {
			t.Errorf("column %q has row index %d, want %d", value.Column, value.TableRowIndex, newRowIndex)
		}
		if value.TableColumnIndex != i+1 {
			t.Errorf("column %q has column index %d, want %d", value.Column, value.TableColumnIndex, i+1)
		}
		values[i] = models.CellValue{Column: value.Column, Value: value.Value, Type: value.Type}
	}
	return values
}

func TestDuplicateRowKeepsSpecialValues(t *testing.T) {
	table := newDuplicateRowTable(
		[]string{"id", "name", "phone", "note", "word", "city", "zip"},
		[]string{"1", "Ada", "NULL&", "EMPTY&", "NULL", "NULL&", "12"},
	)

	// Edits that are not saved yet are part of the row on the screen.
	table.GetCell(1, 5).SetText("Sofia")
	if err := table.AppendNewChange(models.DMLUpdateType, 1, 5, models.CellValue{Type: models.String, Column: "city", Value: "Sofia", TableRowIndex: 1, TableColumnIndex: 5}); err != nil {
		t.Fatal(err)
	}
	if err := table.AppendNewChange(models.DMLUpdateType, 1, 6, models.CellValue{Type: models.Default, Column: "zip", Value: "DEFAULT", TableRowIndex: 1, TableColumnIndex: 6}); err != nil {
		t.Fatal(err)
	}

	want := []models.CellValue{
		{Column: "id", Value: "1", Type: models.String},
		{Column: "name", Value: "Ada", Type: models.String},
		{Column: "phone", Value: "NULL", Type: models.Null},
		{Column: "note", Value: "EMPTY", Type: models.Empty},
		{Column: "word", Value: "NULL", Type: models.String},
		{Column: "city", Value: "Sofia", Type: models.String},
		{Column: "zip", Value: "DEFAULT", Type: models.Default},
	}

	table.duplicateRow()
	if got := duplicatedValues(t, table); !reflect.DeepEqual(got, want) {
		t.Fatalf("duplicated row\n got %v\nwant %v", got, want)
	}

	// The copy itself can be duplicated before it is saved.
	table.Select(2, 0)
	table.duplicateRow()
	if got := duplicatedValues(t, table); !reflect.DeepEqual(got, want) {
		t.Fatalf("duplicate of an unsaved row\n got %v\nwant %v", got, want)
	}
}

func TestDuplicateRowStoresNullInSQLite(t *testing.T) {
	ctx := context.Background()
	db := &drivers.SQLite{}
	if err := db.Connect(ctx, filepath.Join(t.TempDir(), "duplicate.db")); err != nil {
		t.Fatal(err)
	}
	defer db.Connection.Close()

	if _, err := db.Connection.Exec(`
		CREATE TABLE people (id INTEGER PRIMARY KEY, name TEXT, phone TEXT, note TEXT, age INTEGER);
		INSERT INTO people VALUES (1, 'NULL', NULL, '', NULL);
	`); err != nil {
		t.Fatal(err)
	}

	page, err := db.GetRecords(ctx, "main", "people", "", "", 0, 10)
	if err != nil {
		t.Fatal(err)
	}

	table := newDuplicateRowTable(page.Rows[0], page.Rows[1])
	table.SetDatabaseName("main")
	table.SetTableName("people")
	table.duplicateRow()
	(*table.state.listOfDBChanges)[0].Values[0].Value = "2"

	if err := db.ExecutePendingChanges(ctx, *table.state.listOfDBChanges); err != nil {
		t.Fatal(err)
	}

	var same int
	if err := db.Connection.QueryRow(`
		SELECT COUNT(*) FROM people a, people b
		WHERE a.id = 1 AND b.id = 2
		AND a.name IS b.name AND a.phone IS b.phone AND a.note IS b.note AND a.age IS b.age
	`).Scan(&same); err != nil {
		t.Fatal(err)
	}
	if same != 1 {
		t.Error("the duplicated row differs from the original")
	}
}

func TestDuplicateRowKeepsEditedNullAsText(t *testing.T) {
	ctx := context.Background()
	db := &drivers.SQLite{}
	if err := db.Connect(ctx, filepath.Join(t.TempDir(), "edited-null.db")); err != nil {
		t.Fatal(err)
	}
	defer db.Connection.Close()

	if _, err := db.Connection.Exec(`
		CREATE TABLE people (id INTEGER PRIMARY KEY, name TEXT);
		INSERT INTO people VALUES (1, NULL);
	`); err != nil {
		t.Fatal(err)
	}

	page, err := db.GetRecords(ctx, "main", "people", "", "", 0, 10)
	if err != nil {
		t.Fatal(err)
	}

	table := newDuplicateRowTable(page.Rows[0], page.Rows[1])
	table.SetDatabaseName("main")
	table.SetTableName("people")
	table.GetCell(1, 1).SetText("NULL")
	if err := table.AppendNewChange(models.DMLUpdateType, 1, 1, models.CellValue{Type: models.String, Column: "name", Value: "NULL", TableRowIndex: 1, TableColumnIndex: 1}); err != nil {
		t.Fatal(err)
	}

	table.duplicateRow()
	changes := *table.state.listOfDBChanges
	if len(changes) != 2 {
		t.Fatalf("got %d changes, want an update and an insert", len(changes))
	}
	if changes[0].Type != models.DMLUpdateType || changes[0].Values[0].Type != models.String {
		t.Fatalf("original update is %v, want a string", changes[0])
	}
	if changes[1].Type != models.DMLInsertType || changes[1].Values[1].Type != models.String {
		t.Fatalf("duplicated insert is %v, want a string", changes[1])
	}
	changes[1].Values[0].Value = "2"

	if err := db.ExecutePendingChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}

	var same int
	if err := db.Connection.QueryRow(`
		SELECT COUNT(*) FROM people a, people b
		WHERE a.id = 1 AND b.id = 2
		AND a.name = 'NULL' AND b.name = 'NULL' AND a.name IS b.name
	`).Scan(&same); err != nil {
		t.Fatal(err)
	}
	if same != 1 {
		t.Error("the literal NULL on the original and its duplicate differ")
	}
}

func TestDuplicateRowHandlesInsertWithoutPrimaryKeyInfo(t *testing.T) {
	table := newDuplicateRowTable([]string{"id", "name"}, []string{"1", "Ada"})
	table.GetCell(1, 0).SetReference("row-without-key")
	*table.state.listOfDBChanges = append(*table.state.listOfDBChanges, models.DBDMLChange{
		Database: "database",
		Table:    "orders",
		Type:     models.DMLInsertType,
		Values: []models.CellValue{
			{Column: "id", Value: "9", Type: models.String},
			{Column: "name", Value: "Other", Type: models.String},
		},
	})

	table.duplicateRow()
	want := []models.CellValue{
		{Column: "id", Value: "1", Type: models.String},
		{Column: "name", Value: "Ada", Type: models.String},
	}
	if got := duplicatedValues(t, table); !reflect.DeepEqual(got, want) {
		t.Fatalf("duplicated row\n got %v\nwant %v", got, want)
	}
}

func TestDuplicateRowCopiesEditedInsertedRow(t *testing.T) {
	table := newDuplicateRowTable([]string{"id", "name", "note"}, []string{"1", "Ada", "x"})
	insertValues := []models.CellValue{
		{Column: "id", Value: "DEFAULT", Type: models.Default, TableRowIndex: 2, TableColumnIndex: 1},
		{Column: "name", Value: "DEFAULT", Type: models.Default, TableRowIndex: 2, TableColumnIndex: 2},
		{Column: "note", Value: "DEFAULT", Type: models.Default, TableRowIndex: 2, TableColumnIndex: 3},
	}
	*table.state.listOfDBChanges = append(*table.state.listOfDBChanges, models.DBDMLChange{
		Database:       "database",
		Table:          "orders",
		Type:           models.DMLInsertType,
		Values:         insertValues,
		PrimaryKeyInfo: []models.PrimaryKeyInfo{{Name: "", Value: "new-row"}},
	})
	table.AppendNewRow(insertValues, 2, "new-row")
	table.insertShownRecord(2)

	table.GetCell(2, 1).SetText("Grace")
	if err := table.AppendNewChange(models.DMLUpdateType, 2, 1, models.CellValue{Type: models.String, Column: "name", Value: "Grace", TableRowIndex: 2, TableColumnIndex: 1}); err != nil {
		t.Fatal(err)
	}

	table.Select(2, 0)
	table.duplicateRow()
	want := []models.CellValue{
		{Column: "id", Value: "DEFAULT", Type: models.Default},
		{Column: "name", Value: "Grace", Type: models.String},
		{Column: "note", Value: "DEFAULT", Type: models.Default},
	}
	if got := duplicatedValues(t, table); !reflect.DeepEqual(got, want) {
		t.Fatalf("duplicated row\n got %v\nwant %v", got, want)
	}
}

func TestDuplicateRowSkipsEmptyNewRow(t *testing.T) {
	table := newDuplicateRowTable([]string{"id", "name"}, []string{"1", "Ada"})
	insertValues := []models.CellValue{
		{Column: "id", Value: "DEFAULT", Type: models.Default, TableRowIndex: 2, TableColumnIndex: 1},
		{Column: "name", Value: "DEFAULT", Type: models.Default, TableRowIndex: 2, TableColumnIndex: 2},
	}
	*table.state.listOfDBChanges = append(*table.state.listOfDBChanges, models.DBDMLChange{
		Database:       "database",
		Table:          "orders",
		Type:           models.DMLInsertType,
		Values:         insertValues,
		PrimaryKeyInfo: []models.PrimaryKeyInfo{{Name: "", Value: "empty-row"}},
	})
	table.AppendNewRow(insertValues, 2, "empty-row")
	table.insertShownRecord(2)

	table.Select(2, 0)
	table.duplicateRow()
	if got := len(*table.state.listOfDBChanges); got != 1 {
		t.Fatalf("got %d pending changes, want only the original insert", got)
	}
	if got := table.GetRowCount(); got != 3 {
		t.Fatalf("got %d table rows, want 3", got)
	}
}
