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

	values := make([]models.CellValue, len(insert.Values))
	for i, value := range insert.Values {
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
