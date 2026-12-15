package drivers

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

func TestSQLiteERDCompositeAndSelfReference(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{
		`CREATE TABLE parent (id INTEGER, tenant TEXT, PRIMARY KEY (tenant,id))`,
		`CREATE TABLE child (tenant TEXT, parent_id INTEGER, other_id INTEGER, FOREIGN KEY (tenant,parent_id) REFERENCES parent(tenant,id), FOREIGN KEY (tenant,other_id) REFERENCES parent(tenant,id))`,
		`CREATE TABLE implicit_child (tenant TEXT, id INTEGER, FOREIGN KEY (tenant,id) REFERENCES parent)`,
		`CREATE TABLE self (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES self(id))`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	loader := &SQLite{Connection: db}
	schema, err := loader.GetERDSchema(context.Background(), "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(schema.Tables) != 4 || len(schema.ForeignKeys) != 4 {
		t.Fatalf("unexpected catalog: %+v", schema)
	}
	var composite erd.ForeignKey
	for _, fk := range schema.ForeignKeys {
		if fk.FromTable == "child" && len(fk.Pairs) > 1 && fk.Pairs[1].From == "parent_id" {
			composite = fk
		}
	}
	if len(composite.Pairs) != 2 || composite.Pairs[0].From != "tenant" || composite.Pairs[0].To != "tenant" || composite.Pairs[1].From != "parent_id" || composite.Pairs[1].To != "id" {
		t.Fatalf("composite pairs: %+v", composite.Pairs)
	}
	for _, fk := range schema.ForeignKeys {
		if fk.FromTable == "implicit_child" && (len(fk.Pairs) != 2 || fk.Pairs[0].To != "tenant" || fk.Pairs[1].To != "id") {
			t.Fatalf("implicit composite target order: %+v", fk)
		}
	}
	text, err := erd.Render(schema)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(text, "──< 0..*") != 4 {
		t.Fatalf("relationships: %s", text)
	}
}

func TestERDForeignKeyCatalogPreservesCompositeOrder(t *testing.T) {
	for _, tc := range []struct{ provider, schema string }{{DriverPostgres, "public"}, {DriverMySQL, "shop"}, {DriverMSSQL, "dbo"}} {
		t.Run(tc.provider, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			rows := sqlmock.NewRows([]string{"constraint", "from", "schema", "table", "to", "position"}).AddRow("fk_order", "tenant_id", tc.schema, "parent", "tenant_id", 1).AddRow("fk_order", "parent_id", tc.schema, "parent", "id", 2)
			mock.ExpectQuery("SELECT").WillReturnRows(rows)
			catalog := erdCatalog{driver: &mockDriver{}, query: func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
				return db.QueryContext(ctx, q, args...)
			}, provider: tc.provider}
			keys, err := catalog.foreignKeys(context.Background(), "shop", erd.Table{Schema: tc.schema, Name: "child"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(keys) != 1 || len(keys[0].Pairs) != 2 || keys[0].Pairs[0].From != "tenant_id" || keys[0].Pairs[1].From != "parent_id" {
				t.Fatalf("wrong ordered FK: %+v", keys)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestERDForeignKeyPermissionError(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT").WillReturnError(errors.New("permission denied"))
	catalog := erdCatalog{driver: &mockDriver{}, query: db.QueryContext, provider: DriverMySQL}
	_, err = catalog.foreignKeys(context.Background(), "shop", erd.Table{Schema: "shop", Name: "child"}, nil)
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("permission failure lost: %v", err)
	}
}

func TestSQLiteERDCanceledAndIncomplete(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE child(id INTEGER REFERENCES absent(id))`); err != nil {
		t.Fatal(err)
	}
	loader := &SQLite{Connection: db}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := loader.GetERDSchema(ctx, "main"); err == nil {
		t.Fatal("expected cancellation")
	}
	schema, err := loader.GetERDSchema(context.Background(), "main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := erd.Render(schema); err == nil {
		t.Fatal("expected incomplete metadata error")
	}
}

func TestSQLiteERDSpecialIdentifiers(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE "odd' table" ("id space" INTEGER PRIMARY KEY, "say""hi" TEXT)`); err != nil {
		t.Fatal(err)
	}
	schema, err := (&SQLite{Connection: db}).GetERDSchema(context.Background(), "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(schema.Tables) != 1 || schema.Tables[0].Name != "odd' table" || schema.Tables[0].Columns[1].Name != "say\"hi" {
		t.Fatalf("identifier changed: %+v", schema)
	}
	text, err := erd.Render(schema)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, `"id space"`) || !strings.Contains(text, `"say\"hi"`) {
		t.Fatalf("original identifiers not displayed safely: %s", text)
	}
}
