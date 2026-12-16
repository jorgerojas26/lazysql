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
	for _, table := range schema.Tables {
		if !table.KeysKnown {
			t.Errorf("SQLite key metadata was not marked complete for %s", table.Name)
		}
		for _, column := range table.Columns {
			if !column.NullabilityKnown {
				t.Errorf("SQLite nullability was not marked known for %s.%s", table.Name, column.Name)
			}
		}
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

func TestSQLiteERDNeighborhoodLoadsOnlyRelatedTablesAndUniqueKeys(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{
		`CREATE TABLE parent (tenant TEXT, id INTEGER, email TEXT, PRIMARY KEY (tenant,id), UNIQUE (email))`,
		`CREATE TABLE child (tenant TEXT, parent_id INTEGER, FOREIGN KEY (tenant,parent_id) REFERENCES parent(tenant,id))`,
		`CREATE TABLE unrelated (id INTEGER, payload TEXT)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	loader := &SQLite{Connection: db}
	schema, err := loader.GetERDNeighborhood(context.Background(), "main", erd.TableRef{Name: "parent"})
	if err != nil {
		t.Fatal(err)
	}
	if len(schema.Tables) != 2 || len(schema.ForeignKeys) != 1 {
		t.Fatalf("neighborhood should contain parent and direct child only: %+v", schema)
	}
	for _, table := range schema.Tables {
		if table.Name == "unrelated" {
			t.Fatal("unrelated table was loaded into the ERD neighborhood")
		}
		if !table.KeysKnown {
			t.Errorf("key metadata not marked complete for %s", table.Name)
		}
		if table.Name == "parent" {
			found := false
			for _, key := range table.UniqueConstraints {
				if len(key.Columns) == 1 && key.Columns[0] == "email" {
					found = true
				}
			}
			if !found {
				t.Fatalf("unique constraint metadata missing: %+v", table.UniqueConstraints)
			}
		}
	}
	if got := schema.ForeignKeys[0].Pairs; len(got) != 2 || got[0].From != "tenant" || got[1].From != "parent_id" {
		t.Fatalf("composite FK order changed: %+v", got)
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

func TestERDIncomingForeignKeyCatalogPreservesSchemaAndOrder(t *testing.T) {
	for _, tc := range []struct{ provider, schema string }{{DriverPostgres, "public"}, {DriverMySQL, "shop"}, {DriverMSSQL, "dbo"}} {
		t.Run(tc.provider, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			rows := sqlmock.NewRows([]string{"constraint", "from_column", "from_schema", "from_table", "to_schema", "to_table", "to_column", "position"}).
				AddRow("fk_child_parent", "tenant_id", tc.schema, "child", tc.schema, "parent", "tenant_id", 1).
				AddRow("fk_child_parent", "parent_id", tc.schema, "child", tc.schema, "parent", "id", 2)
			mock.ExpectQuery("SELECT").WillReturnRows(rows)
			catalog := erdCatalog{driver: &mockDriver{}, query: func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
				return db.QueryContext(ctx, q, args...)
			}, provider: tc.provider}
			keys, err := catalog.incomingForeignKeys(context.Background(), "shop", erd.TableRef{Schema: tc.schema, Name: "parent"})
			if err != nil {
				t.Fatal(err)
			}
			if len(keys) != 1 || keys[0].FromTable != "child" || keys[0].ToTable != "parent" || len(keys[0].Pairs) != 2 || keys[0].Pairs[1].From != "parent_id" {
				t.Fatalf("unexpected incoming FK metadata: %+v", keys)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestClickHouseERDColumnsReadNullabilityFromType(t *testing.T) {
	columns, err := erdColumns(DriverClickHouse, [][]string{
		{"name", "type"},
		{"id", "UInt64"},
		{"nickname", "Nullable(String)"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(columns) != 2 || columns[0].Nullable || !columns[1].Nullable || !columns[0].NullabilityKnown || !columns[1].NullabilityKnown {
		t.Fatalf("ClickHouse nullability was not parsed from column types: %+v", columns)
	}
}

func TestERDColumnNullabilityKnowledgeAcrossRelationalDrivers(t *testing.T) {
	for _, tc := range []struct {
		provider string
		rows     [][]string
	}{
		{DriverPostgres, [][]string{{"column_name", "data_type", "is_nullable"}, {"required", "integer", "NO"}, {"optional", "integer", "YES"}}},
		{DriverMySQL, [][]string{{"COLUMN_NAME", "DATA_TYPE", "IS_NULLABLE"}, {"required", "int", "NO"}, {"optional", "int", "YES"}}},
		{DriverSqlite, [][]string{{"cid", "name", "type", "notnull", "dflt_value", "pk"}, {"0", "required", "integer", "1", "", "0"}, {"1", "optional", "integer", "0", "", "0"}}},
		{DriverMSSQL, [][]string{{"column_name", "data_type", "is_nullable"}, {"required", "int", "false"}, {"optional", "int", "true"}}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			columns, err := erdColumns(tc.provider, tc.rows)
			if err != nil {
				t.Fatal(err)
			}
			if len(columns) != 2 || !columns[0].NullabilityKnown || columns[0].Nullable || !columns[1].NullabilityKnown || !columns[1].Nullable {
				t.Fatalf("unexpected nullability metadata: %+v", columns)
			}
		})
	}
	columns, err := erdColumns(DriverPostgres, [][]string{{"column_name", "data_type", "is_nullable"}, {"uncertain", "integer", ""}})
	if err != nil {
		t.Fatal(err)
	}
	if columns[0].NullabilityKnown {
		t.Fatalf("empty nullability metadata should remain unknown: %+v", columns[0])
	}
}

func TestERDUniqueConstraintsPreserveCompositeOrder(t *testing.T) {
	for _, tc := range []struct{ provider, schema string }{{DriverPostgres, "public"}, {DriverMySQL, "shop"}, {DriverMSSQL, "dbo"}} {
		t.Run(tc.provider, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			rows := sqlmock.NewRows([]string{"constraint", "column", "position"}).AddRow("uq_tenant_email", "tenant_id", 1).AddRow("uq_tenant_email", "email", 2)
			mock.ExpectQuery("SELECT").WillReturnRows(rows)
			catalog := erdCatalog{driver: &mockDriver{}, query: func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
				return db.QueryContext(ctx, q, args...)
			}, provider: tc.provider}
			keys, err := catalog.uniqueConstraints(context.Background(), "shop", tc.schema, "users")
			if err != nil {
				t.Fatal(err)
			}
			if len(keys) != 1 || len(keys[0].Columns) != 2 || keys[0].Columns[0] != "tenant_id" || keys[0].Columns[1] != "email" {
				t.Fatalf("unique-key column order changed: %+v", keys)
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
