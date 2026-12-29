package drivers

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	"github.com/jorgerojas26/lazysql/internal/erd"
)

func erdMockCatalog(db *sql.DB, provider string) erdCatalog {
	return erdCatalog{
		driver:   erdMockDriverFor(provider, db),
		query:    db.QueryContext,
		provider: provider,
	}
}

func erdMockDriverFor(provider string, db *sql.DB) Driver {
	switch provider {
	case DriverPostgres:
		return &Postgres{Connection: db}
	case DriverMySQL:
		return &MySQL{Connection: db}
	case DriverMSSQL:
		return &MSSQL{Connection: db}
	case DriverClickHouse:
		return &ClickHouse{Connection: db}
	default:
		return &mockDriver{}
	}
}

func TestERDLoadBatchesCatalogQueries(t *testing.T) {
	t.Run("postgres", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		pg := &Postgres{Connection: db, CurrentDatabase: "shop"}
		mock.ExpectQuery(`SELECT table_schema,table_name FROM information_schema\.tables`).
			WithArgs("shop").
			WillReturnRows(sqlmock.NewRows([]string{"table_schema", "table_name"}).
				AddRow("public", "parent").AddRow("public", "child").AddRow("public", "item"))
		mock.ExpectQuery(`FROM information_schema\.columns c`).
			WithArgs("shop", "public", "child", "public", "item", "public", "parent").
			WillReturnRows(sqlmock.NewRows([]string{"table_schema", "table_name", "column_name", "data_type", "is_nullable", "column_default", "comment"}).
				AddRow("public", "child", "id", "integer", "NO", "", "").
				AddRow("public", "child", "parent_id", "integer", "NO", "", "").
				AddRow("public", "item", "id", "integer", "NO", "", "").
				AddRow("public", "parent", "id", "integer", "NO", "", ""))
		mock.ExpectQuery(`WHERE k\.contype='p'`).
			WillReturnRows(sqlmock.NewRows([]string{"schema", "table", "column", "position"}).
				AddRow("public", "parent", "id", 1).AddRow("public", "child", "id", 1).AddRow("public", "item", "id", 1))
		mock.ExpectQuery(`FROM pg_class t JOIN pg_namespace`).
			WillReturnRows(sqlmock.NewRows([]string{"schema", "table", "name", "column", "position"}))
		mock.ExpectQuery(`WHERE k\.contype='f'`).
			WillReturnRows(sqlmock.NewRows([]string{"name", "from", "from_schema", "from_table", "to_schema", "to_table", "to", "position"}).
				AddRow("fk_child_parent", "parent_id", "public", "child", "public", "parent", "id", 1))
		schema, err := pg.GetERDSchema(context.Background(), "shop")
		if err != nil {
			t.Fatal(err)
		}
		if len(schema.Tables) != 3 || len(schema.ForeignKeys) != 1 {
			t.Fatalf("unexpected schema: %+v", schema)
		}
		if err := schema.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("mysql", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		mysql := &MySQL{Connection: db}
		mock.ExpectQuery(`SELECT table_name FROM information_schema\.tables WHERE table_schema=\?`).
			WithArgs("shop").
			WillReturnRows(sqlmock.NewRows([]string{"table_name"}).AddRow("parent").AddRow("child").AddRow("item"))
		mock.ExpectQuery(`FROM information_schema\.COLUMNS`).
			WithArgs("shop", "child", "item", "parent").
			WillReturnRows(sqlmock.NewRows([]string{"table_name", "column_name", "column_type", "collation", "is_nullable", "column_key", "column_default", "extra", "privileges", "comment"}).
				AddRow("child", "id", "int", "", "NO", "", "", "", "", "").
				AddRow("child", "parent_id", "int", "", "NO", "", "", "", "", "").
				AddRow("item", "id", "int", "", "NO", "", "", "", "", "").
				AddRow("parent", "id", "int", "", "NO", "", "", "", "", ""))
		mock.ExpectQuery(`CONSTRAINT_NAME='PRIMARY'`).
			WithArgs("shop").
			WillReturnRows(sqlmock.NewRows([]string{"table_schema", "table_name", "column_name", "position"}).
				AddRow("shop", "parent", "id", 1).AddRow("shop", "child", "id", 1).AddRow("shop", "item", "id", 1))
		mock.ExpectQuery(`tc\.CONSTRAINT_TYPE='UNIQUE'`).
			WithArgs("shop").
			WillReturnRows(sqlmock.NewRows([]string{"schema", "table", "name", "column", "position"}))
		mock.ExpectQuery(`WHERE TABLE_SCHEMA=\? AND REFERENCED_TABLE_SCHEMA=\?`).
			WithArgs("shop", "shop").
			WillReturnRows(sqlmock.NewRows([]string{"name", "from", "from_schema", "from_table", "to_schema", "to_table", "to", "position"}).
				AddRow("fk_child_parent", "parent_id", "shop", "child", "shop", "parent", "id", 1))
		schema, err := mysql.GetERDSchema(context.Background(), "shop")
		if err != nil {
			t.Fatal(err)
		}
		if len(schema.Tables) != 3 || len(schema.ForeignKeys) != 1 {
			t.Fatalf("unexpected schema: %+v", schema)
		}
		if err := schema.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("mssql", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		mssql := &MSSQL{Connection: db}
		mock.ExpectQuery(`FROM \[shop\]\.sys\.tables AS t`).
			WillReturnRows(sqlmock.NewRows([]string{"schema_name", "table_name"}).
				AddRow("public", "parent").AddRow("public", "child").AddRow("public", "item"))
		mock.ExpectQuery(`(?s)^USE \[shop\]; \s*SELECT s\.name AS schema_name.*FROM sys\.tables t.*sys\.columns c`).
			WithArgs("public", "child", "public", "item", "public", "parent").
			WillReturnRows(sqlmock.NewRows([]string{"schema_name", "table_name", "column_name", "data_type", "is_nullable", "column_default", "comment"}).
				AddRow("public", "child", "id", "int", "NO", "", "").
				AddRow("public", "child", "parent_id", "int", "NO", "", "").
				AddRow("public", "item", "id", "int", "NO", "", "").
				AddRow("public", "parent", "id", "int", "NO", "", ""))
		mock.ExpectQuery(`(?s)^USE \[shop\]; \s*SELECT s\.name.*FROM sys\.key_constraints`).
			WillReturnRows(sqlmock.NewRows([]string{"schema", "table", "column", "position"}).
				AddRow("public", "parent", "id", 1).AddRow("public", "child", "id", 1).AddRow("public", "item", "id", 1))
		mock.ExpectQuery(`(?s)^USE \[shop\]; \s*SELECT s\.name.*FROM sys\.indexes`).
			WillReturnRows(sqlmock.NewRows([]string{"schema", "table", "name", "column", "position"}))
		mock.ExpectQuery(`(?s)^USE \[shop\]; \s*SELECT fk\.name.*FROM sys\.foreign_keys`).
			WillReturnRows(sqlmock.NewRows([]string{"name", "from", "from_schema", "from_table", "to_schema", "to_table", "to", "position"}).
				AddRow("fk_child_parent", "parent_id", "public", "child", "public", "parent", "id", 1))
		schema, err := mssql.GetERDSchema(context.Background(), "shop")
		if err != nil {
			t.Fatal(err)
		}
		if len(schema.Tables) != 3 || len(schema.ForeignKeys) != 1 {
			t.Fatalf("unexpected schema: %+v", schema)
		}
		if err := schema.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestMSSQLERDAzureQualifiesCatalogQueries(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mssql := &MSSQL{Connection: db, isAzureSQL: true}
	mock.ExpectQuery(`FROM \[analytics\]\.sys\.tables AS t`).
		WillReturnRows(sqlmock.NewRows([]string{"schema_name", "table_name"}).AddRow("dbo", "parent"))
	mock.ExpectQuery(`(?s)^\s*SELECT s\.name AS schema_name.*FROM \[analytics\]\.sys\.tables t.*\[analytics\]\.sys\.columns c`).
		WithArgs("dbo", "parent").
		WillReturnRows(sqlmock.NewRows([]string{"schema_name", "table_name", "column_name", "data_type", "is_nullable", "column_default", "comment"}).
			AddRow("dbo", "parent", "id", "int", "NO", "", ""))
	mock.ExpectQuery(`(?s)^\s*SELECT s\.name.*FROM \[analytics\]\.sys\.key_constraints`).
		WillReturnRows(sqlmock.NewRows([]string{"schema", "table", "column", "position"}).AddRow("dbo", "parent", "id", 1))
	mock.ExpectQuery(`(?s)^\s*SELECT s\.name.*FROM \[analytics\]\.sys\.indexes`).
		WillReturnRows(sqlmock.NewRows([]string{"schema", "table", "name", "column", "position"}))
	mock.ExpectQuery(`(?s)^\s*SELECT fk\.name.*FROM \[analytics\]\.sys\.foreign_keys`).
		WillReturnRows(sqlmock.NewRows([]string{"name", "from", "from_schema", "from_table", "to_schema", "to_table", "to", "position"}))
	schema, err := mssql.GetERDSchema(context.Background(), "analytics")
	if err != nil {
		t.Fatal(err)
	}
	if len(schema.Tables) != 1 || schema.Tables[0].Name != "parent" {
		t.Fatalf("unexpected schema: %+v", schema)
	}
	if err := schema.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestMySQLERDUsesSelectedSchemaAndIsolatesCrossDatabaseForeignKeys(t *testing.T) {
	t.Run("columns use requested schema", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		catalog := erdMockCatalog(db, DriverMySQL)
		mock.ExpectQuery(`FROM information_schema\.COLUMNS WHERE TABLE_SCHEMA=\? AND TABLE_NAME=\?`).
			WithArgs("otherdb", "child").
			WillReturnRows(sqlmock.NewRows([]string{"COLUMN_NAME", "DATA_TYPE", "IS_NULLABLE"}).AddRow("id", "int", "NO"))
		rows, err := catalog.tableColumns(context.Background(), "shop", "otherdb", "child")
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[1][0] != "id" {
			t.Fatalf("unexpected rows: %+v", rows)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("outgoing foreign keys stay in selected database", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		catalog := erdMockCatalog(db, DriverMySQL)
		mock.ExpectQuery(`FROM information_schema\.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA=\? AND TABLE_NAME=\? AND REFERENCED_TABLE_SCHEMA=\? AND REFERENCED_TABLE_NAME IS NOT NULL`).
			WithArgs("shop", "child", "shop").
			WillReturnRows(sqlmock.NewRows([]string{"name", "from", "to_schema", "to_table", "to", "position"}))
		keys, err := catalog.foreignKeys(context.Background(), "shop", erd.Table{Schema: "shop", Name: "child"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(keys) != 0 {
			t.Fatalf("cross-database FK leaked into schema scope: %+v", keys)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("incoming foreign keys stay in selected database", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		catalog := erdMockCatalog(db, DriverMySQL)
		mock.ExpectQuery(`WHERE REFERENCED_TABLE_SCHEMA=\? AND REFERENCED_TABLE_NAME=\? AND TABLE_SCHEMA=\?`).
			WithArgs("shop", "parent", "shop").
			WillReturnRows(sqlmock.NewRows([]string{"name", "from", "from_schema", "from_table", "to_schema", "to_table", "to", "position"}))
		keys, err := catalog.incomingForeignKeys(context.Background(), "shop", erd.TableRef{Schema: "shop", Name: "parent"})
		if err != nil {
			t.Fatal(err)
		}
		if len(keys) != 0 {
			t.Fatalf("cross-database incoming FK leaked into neighborhood: %+v", keys)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("neighborhood validates when cross database rows are filtered out", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		mysql := &MySQL{Connection: db}
		centerQueries := func() {
			mock.ExpectQuery(`FROM information_schema\.COLUMNS WHERE TABLE_SCHEMA=\? AND TABLE_NAME=\?`).
				WithArgs("shop", "parent").
				WillReturnRows(sqlmock.NewRows([]string{"COLUMN_NAME", "DATA_TYPE", "IS_NULLABLE"}).AddRow("id", "int", "NO"))
			mock.ExpectQuery(`CONSTRAINT_NAME='PRIMARY'`).
				WithArgs("shop", "parent").
				WillReturnRows(sqlmock.NewRows([]string{"COLUMN_NAME"}).AddRow("id"))
			mock.ExpectQuery(`tc\.CONSTRAINT_TYPE='UNIQUE'`).
				WithArgs("shop", "parent").
				WillReturnRows(sqlmock.NewRows([]string{"name", "column", "position"}))
		}
		centerQueries()
		mock.ExpectQuery(`FROM information_schema\.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA=\? AND TABLE_NAME=\? AND REFERENCED_TABLE_SCHEMA=\? AND REFERENCED_TABLE_NAME IS NOT NULL`).
			WithArgs("shop", "parent", "shop").
			WillReturnRows(sqlmock.NewRows([]string{"name", "from", "to_schema", "to_table", "to", "position"}))
		mock.ExpectQuery(`WHERE REFERENCED_TABLE_SCHEMA=\? AND REFERENCED_TABLE_NAME=\? AND TABLE_SCHEMA=\?`).
			WithArgs("shop", "parent", "shop").
			WillReturnRows(sqlmock.NewRows([]string{"name", "from", "from_schema", "from_table", "to_schema", "to_table", "to", "position"}))
		centerQueries()
		schema, err := mysql.GetERDNeighborhood(context.Background(), "shop", erd.TableRef{Schema: "shop", Name: "parent"})
		if err != nil {
			t.Fatal(err)
		}
		if len(schema.Tables) != 1 || len(schema.ForeignKeys) != 0 {
			t.Fatalf("unexpected neighborhood: %+v", schema)
		}
		if err := schema.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestERDCatalogTableColumnsAndListTablesAcrossDrivers(t *testing.T) {
	t.Run("postgres columns", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		mock.ExpectQuery(`FROM information_schema\.columns WHERE table_catalog=\$1 AND table_schema=\$2 AND table_name=\$3`).
			WithArgs("shop", "public", "parent").
			WillReturnRows(sqlmock.NewRows([]string{"column_name", "data_type", "is_nullable"}).AddRow("id", "integer", "NO"))
		rows, err := erdMockCatalog(db, DriverPostgres).tableColumns(context.Background(), "shop", "public", "parent")
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[1][0] != "id" {
			t.Fatalf("unexpected rows: %+v", rows)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("mssql query uses database qualification", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		mssql := &MSSQL{Connection: db, isAzureSQL: true}
		mock.ExpectQuery(`FROM \[analytics\]\.sys\.columns c.*WHERE s\.name=@p1 AND t\.name=@p2`).
			WithArgs("dbo", "child").
			WillReturnRows(sqlmock.NewRows([]string{"column_name", "data_type", "is_nullable"}).AddRow("id", "int", "NO"))
		catalog := erdCatalog{driver: mssql, query: func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
			return db.QueryContext(ctx, mssql.catalogQuery("analytics", q), args...)
		}, provider: DriverMSSQL}
		rows, err := catalog.tableColumns(context.Background(), "analytics", "dbo", "child")
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[1][0] != "id" {
			t.Fatalf("unexpected rows: %+v", rows)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("clickhouse tables and columns", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		catalog := erdMockCatalog(db, DriverClickHouse)
		mock.ExpectQuery(`SELECT name FROM system\.tables WHERE database=\?`).
			WithArgs("warehouse").
			WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("events").AddRow("users"))
		groups, err := catalog.listTables(context.Background(), "warehouse")
		if err != nil {
			t.Fatal(err)
		}
		if len(groups["warehouse"]) != 2 {
			t.Fatalf("unexpected tables: %+v", groups)
		}
		mock.ExpectQuery(`FROM system\.columns WHERE database=\? AND table=\?`).
			WithArgs("warehouse", "events").
			WillReturnRows(sqlmock.NewRows([]string{"name", "type"}).AddRow("id", "UInt64").AddRow("nickname", "Nullable(String)"))
		rows, err := catalog.tableColumns(context.Background(), "warehouse", "", "events")
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 3 {
			t.Fatalf("unexpected rows: %+v", rows)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestClickHouseERDLoadUsesBatchedColumnQuery(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	clickhouse := &ClickHouse{Connection: db}
	mock.ExpectQuery(`SELECT name FROM system\.tables WHERE database=\?`).
		WithArgs("warehouse").
		WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("events").AddRow("users"))
	mock.ExpectQuery(`SELECT table,name,type FROM system\.columns WHERE database=\?`).
		WithArgs("warehouse").
		WillReturnRows(sqlmock.NewRows([]string{"table", "name", "type"}).
			AddRow("events", "id", "UInt64").
			AddRow("events", "user_id", "Nullable(UInt64)").
			AddRow("users", "id", "UInt64"))
	schema, err := clickhouse.GetERDSchema(context.Background(), "warehouse")
	if err != nil {
		t.Fatal(err)
	}
	if len(schema.Tables) != 2 || len(schema.ForeignKeys) != 0 {
		t.Fatalf("unexpected schema: %+v", schema)
	}
	if err := schema.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, table := range schema.Tables {
		if table.Name == "events" && (len(table.Columns) != 2 || !table.Columns[1].NullabilityKnown || !table.Columns[1].Nullable) {
			t.Fatalf("ClickHouse nullable metadata missing: %+v", table.Columns)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestMSSQLCatalogQueryHandlesAzureAndSQLServerPrefixes(t *testing.T) {
	azure := &MSSQL{isAzureSQL: true}
	got := azure.catalogQuery("analytics", "SELECT * FROM sys.columns")
	if strings.Contains(got, "USE ") || !strings.Contains(got, "[analytics].sys.columns") {
		t.Fatalf("Azure catalog query = %q", got)
	}
	server := &MSSQL{}
	got = server.catalogQuery("analytics", "SELECT * FROM sys.columns")
	if !strings.HasPrefix(got, "USE [analytics]; ") || !strings.Contains(got, "FROM sys.columns") {
		t.Fatalf("SQL Server catalog query = %q", got)
	}
}
