package drivers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/jorgerojas26/lazysql/internal/erd"
)

const maxERDTables = 2000

type erdCatalog struct {
	driver   Driver
	query    func(context.Context, string, ...any) (*sql.Rows, error)
	provider string
}

func (db *Postgres) GetERDSchema(ctx context.Context, database string) (erd.Schema, error) {
	conn, closeConn, err := db.connectionFor(contextOrBackground(ctx), database)
	if err != nil {
		return erd.Schema{}, err
	}
	if closeConn {
		defer conn.Close()
	}
	return (erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return conn.QueryContext(ctx, q, args...)
	}, DriverPostgres}).load(ctx, database)
}
func (db *MySQL) GetERDSchema(ctx context.Context, database string) (erd.Schema, error) {
	return (erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return db.Connection.QueryContext(ctx, q, args...)
	}, DriverMySQL}).load(ctx, database)
}
func (db *SQLite) GetERDSchema(ctx context.Context, database string) (erd.Schema, error) {
	return (erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return db.Connection.QueryContext(ctx, q, args...)
	}, DriverSqlite}).load(ctx, database)
}
func (db *MSSQL) GetERDSchema(ctx context.Context, database string) (erd.Schema, error) {
	return (erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return db.Connection.QueryContext(ctx, db.databasePrefix(database)+q, args...)
	}, DriverMSSQL}).load(ctx, database)
}
func (db *ClickHouse) GetERDSchema(ctx context.Context, database string) (erd.Schema, error) {
	return (erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return db.Connection.QueryContext(ctx, q, args...)
	}, DriverClickHouse}).load(ctx, database)
}

func (c erdCatalog) load(ctx context.Context, database string) (erd.Schema, error) {
	ctx = contextOrBackground(ctx)
	if database == "" {
		return erd.Schema{}, errors.New("database name is required")
	}
	groups, err := c.listTables(ctx, database)
	if err != nil {
		return erd.Schema{}, err
	}
	result := erd.Schema{Database: database}
	total := 0
	for _, names := range groups {
		total += len(names)
		if total > maxERDTables {
			return erd.Schema{}, fmt.Errorf("ERD exceeds %d tables; choose a smaller database", maxERDTables)
		}
	}
	result.Tables = make([]erd.Table, 0, total)
	schemas := make([]string, 0, len(groups))
	for name := range groups {
		schemas = append(schemas, name)
	}
	sort.Strings(schemas)
	for _, schema := range schemas {
		names := append([]string(nil), groups[schema]...)
		sort.Strings(names)
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return erd.Schema{}, err
			}
			tableSchema := schema
			if c.provider == DriverSqlite || c.provider == DriverClickHouse {
				tableSchema = ""
			}
			t := erd.Table{Schema: tableSchema, Name: name}
			lookup := name
			if c.provider == DriverPostgres || c.provider == DriverMSSQL {
				lookup = schema + "." + name
			}
			rows, err := c.tableColumns(ctx, database, tableSchema, name)
			if err != nil {
				return erd.Schema{}, fmt.Errorf("columns for %s: %w", lookup, err)
			}
			t.Columns, err = erdColumns(c.provider, rows)
			if err != nil {
				return erd.Schema{}, fmt.Errorf("columns for %s: %w", lookup, err)
			}
			t.PrimaryKey, err = c.primaryKey(ctx, database, tableSchema, name, lookup, rows)
			if err != nil {
				return erd.Schema{}, err
			}
			result.Tables = append(result.Tables, t)
		}
	}
	if c.provider != DriverClickHouse {
		for _, table := range result.Tables {
			if err := ctx.Err(); err != nil {
				return erd.Schema{}, err
			}
			keys, err := c.foreignKeys(ctx, database, table, result.Tables)
			if err != nil {
				return erd.Schema{}, fmt.Errorf("foreign keys for %s: %w", erd.Qualified(table.Schema, table.Name), err)
			}
			result.ForeignKeys = append(result.ForeignKeys, keys...)
		}
	}
	return result, nil
}

func (c erdCatalog) listTables(ctx context.Context, database string) (map[string][]string, error) {
	var query string
	var args []any
	var withSchema bool
	switch c.provider {
	case DriverPostgres:
		query = `SELECT table_schema,table_name FROM information_schema.tables WHERE table_catalog=$1 AND table_type='BASE TABLE' AND table_schema NOT IN ('pg_catalog','information_schema') ORDER BY table_schema,table_name`
		args = []any{database}
		withSchema = true
	case DriverMySQL:
		query = `SELECT table_name FROM information_schema.tables WHERE table_schema=? AND table_type='BASE TABLE' ORDER BY table_name`
		args = []any{database}
	case DriverSqlite:
		query = `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`
	case DriverClickHouse:
		query = `SELECT name FROM system.tables WHERE database=? AND NOT is_temporary AND engine NOT IN ('View','MaterializedView','LiveView','WindowView') ORDER BY name`
		args = []any{database}
	case DriverMSSQL:
		return c.driver.GetTables(ctx, database)
	default:
		return nil, fmt.Errorf("unsupported ERD provider %q", c.provider)
	}
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string][]string{}
	for rows.Next() {
		var schema, name string
		if withSchema {
			err = rows.Scan(&schema, &name)
		} else {
			err = rows.Scan(&name)
			schema = database
		}
		if err != nil {
			return nil, err
		}
		result[schema] = append(result[schema], name)
	}
	return result, rows.Err()
}

func erdColumns(provider string, rows [][]string) ([]erd.Column, error) {
	if len(rows) == 0 {
		return nil, errors.New("missing column headers")
	}
	index := func(names ...string) int {
		for _, n := range names {
			for i, h := range rows[0] {
				if strings.EqualFold(h, n) {
					return i
				}
			}
		}
		return -1
	}
	name, typeIdx, nullable := index("column_name", "Field", "name"), index("data_type", "Type", "type"), index("is_nullable", "Null", "notnull")
	if name < 0 || typeIdx < 0 {
		return nil, errors.New("missing column metadata")
	}
	result := make([]erd.Column, 0, len(rows)-1)
	for _, r := range rows[1:] {
		if name >= len(r) || typeIdx >= len(r) {
			return nil, errors.New("short column metadata row")
		}
		col := erd.Column{Name: r[name], Type: r[typeIdx]}
		if nullable >= 0 && nullable < len(r) {
			v := strings.ToUpper(r[nullable])
			if provider == DriverSqlite {
				col.Nullable = v == "0"
			} else {
				col.Nullable = v == "YES" || v == "TRUE" || v == "1"
			}
		}
		result = append(result, col)
	}
	return result, nil
}

func (c erdCatalog) tableColumns(ctx context.Context, database, schema, name string) ([][]string, error) {
	var query string
	var args []any
	switch c.provider {
	case DriverPostgres:
		query = `SELECT column_name,data_type,is_nullable FROM information_schema.columns WHERE table_catalog=$1 AND table_schema=$2 AND table_name=$3 ORDER BY ordinal_position`
		args = []any{database, schema, name}
	case DriverMySQL:
		query = `SELECT COLUMN_NAME,DATA_TYPE,IS_NULLABLE FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=? AND TABLE_NAME=? ORDER BY ORDINAL_POSITION`
		args = []any{database, name}
	case DriverMSSQL:
		query = `SELECT c.name AS column_name,typ.name AS data_type,c.is_nullable FROM sys.columns c JOIN sys.tables t ON t.object_id=c.object_id JOIN sys.schemas s ON s.schema_id=t.schema_id JOIN sys.types typ ON typ.user_type_id=c.user_type_id WHERE s.name=@p1 AND t.name=@p2 ORDER BY c.column_id`
		args = []any{schema, name}
	case DriverClickHouse:
		query = `SELECT name,type FROM system.columns WHERE database=? AND table=? ORDER BY position`
		args = []any{database, name}
	case DriverSqlite:
		query = "PRAGMA table_info('" + strings.ReplaceAll(name, "'", "''") + "')"
	default:
		return nil, fmt.Errorf("unsupported ERD provider %q", c.provider)
	}
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanERDRows(rows)
}

func scanERDRows(rows *sql.Rows) ([][]string, error) {
	headers, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	result := [][]string{headers}
	for rows.Next() {
		values := make([]sql.RawBytes, len(headers))
		dest := make([]any, len(headers))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		entry := make([]string, len(headers))
		for i, v := range values {
			entry[i] = string(v)
		}
		result = append(result, entry)
	}
	return result, rows.Err()
}

func (c erdCatalog) primaryKey(ctx context.Context, database, schema, name, lookup string, columns [][]string) ([]string, error) {
	switch c.provider {
	case DriverPostgres:
		rows, err := c.query(ctx, `SELECT a.attname FROM pg_constraint k JOIN pg_class t ON t.oid=k.conrelid JOIN pg_namespace n ON n.oid=t.relnamespace JOIN LATERAL unnest(k.conkey) WITH ORDINALITY AS x(attnum,pos) ON true JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=x.attnum WHERE k.contype='p' AND n.nspname=$1 AND t.relname=$2 ORDER BY x.pos`, schema, name)
		return firstColumn(rows, err)
	case DriverMySQL:
		rows, err := c.query(ctx, `SELECT COLUMN_NAME FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA=? AND TABLE_NAME=? AND CONSTRAINT_NAME='PRIMARY' ORDER BY ORDINAL_POSITION`, database, name)
		return firstColumn(rows, err)
	case DriverSqlite:
		idx := -1
		nameIdx := -1
		for i, h := range columns[0] {
			if h == "pk" {
				idx = i
			}
			if h == "name" {
				nameIdx = i
			}
		}
		if idx < 0 || nameIdx < 0 {
			return nil, errors.New("missing SQLite PK ordinal")
		}
		type item struct {
			pos  int
			name string
		}
		var items []item
		for _, r := range columns[1:] {
			if idx >= len(r) {
				return nil, errors.New("short SQLite column row")
			}
			pos, _ := strconv.Atoi(r[idx])
			if pos > 0 {
				items = append(items, item{pos, r[nameIdx]})
			}
		}
		sort.Slice(items, func(i, j int) bool { return items[i].pos < items[j].pos })
		var names []string
		for _, v := range items {
			names = append(names, v.name)
		}
		return names, nil
	case DriverMSSQL:
		rows, err := c.query(ctx, `SELECT col.name FROM sys.key_constraints k JOIN sys.tables t ON t.object_id=k.parent_object_id JOIN sys.schemas s ON s.schema_id=t.schema_id JOIN sys.index_columns ic ON ic.object_id=t.object_id AND ic.index_id=k.unique_index_id JOIN sys.columns col ON col.object_id=t.object_id AND col.column_id=ic.column_id WHERE k.type='PK' AND s.name=@p1 AND t.name=@p2 ORDER BY ic.key_ordinal`, schema, name)
		return firstColumn(rows, err)
	case DriverClickHouse:
		// ClickHouse's primary key is a sparse index expression, not a
		// relational PRIMARY KEY constraint.
		return nil, nil
	default:
		return c.driver.GetPrimaryKeyColumnNames(ctx, database, lookup)
	}
}

func firstColumn(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		result = append(result, s)
	}
	return result, rows.Err()
}

func (c erdCatalog) foreignKeys(ctx context.Context, database string, table erd.Table, tables []erd.Table) ([]erd.ForeignKey, error) {
	if c.provider == DriverSqlite {
		return c.sqliteForeignKeys(ctx, database, table, tables)
	}
	var query string
	var args []any
	switch c.provider {
	case DriverPostgres:
		query = `SELECT k.conname,a.attname,rn.nspname,rt.relname,ra.attname,x.pos FROM pg_constraint k JOIN pg_class t ON t.oid=k.conrelid JOIN pg_namespace n ON n.oid=t.relnamespace JOIN pg_class rt ON rt.oid=k.confrelid JOIN pg_namespace rn ON rn.oid=rt.relnamespace JOIN LATERAL unnest(k.conkey,k.confkey) WITH ORDINALITY AS x(src,dst,pos) ON true JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=x.src JOIN pg_attribute ra ON ra.attrelid=rt.oid AND ra.attnum=x.dst WHERE k.contype='f' AND n.nspname=$1 AND t.relname=$2 ORDER BY k.oid,x.pos`
		args = []any{table.Schema, table.Name}
	case DriverMySQL:
		query = `SELECT CONSTRAINT_NAME,COLUMN_NAME,REFERENCED_TABLE_SCHEMA,REFERENCED_TABLE_NAME,REFERENCED_COLUMN_NAME,ORDINAL_POSITION FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA=? AND TABLE_NAME=? AND REFERENCED_TABLE_NAME IS NOT NULL ORDER BY CONSTRAINT_NAME,ORDINAL_POSITION`
		args = []any{database, table.Name}
	case DriverMSSQL:
		query = `SELECT fk.name,c.name,rs.name,rt.name,rc.name,fkc.constraint_column_id FROM sys.foreign_keys fk JOIN sys.foreign_key_columns fkc ON fkc.constraint_object_id=fk.object_id JOIN sys.tables t ON t.object_id=fk.parent_object_id JOIN sys.schemas s ON s.schema_id=t.schema_id JOIN sys.tables rt ON rt.object_id=fk.referenced_object_id JOIN sys.schemas rs ON rs.schema_id=rt.schema_id JOIN sys.columns c ON c.object_id=fkc.parent_object_id AND c.column_id=fkc.parent_column_id JOIN sys.columns rc ON rc.object_id=fkc.referenced_object_id AND rc.column_id=fkc.referenced_column_id WHERE s.name=@p1 AND t.name=@p2 ORDER BY fk.object_id,fkc.constraint_column_id`
		args = []any{table.Schema, table.Name}
	default:
		return nil, fmt.Errorf("unsupported ERD provider %q", c.provider)
	}
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []erd.ForeignKey
	for rows.Next() {
		var name, from, toSchema, toTable, to string
		var position int
		if err := rows.Scan(&name, &from, &toSchema, &toTable, &to, &position); err != nil {
			return nil, err
		}
		if position < 1 {
			return nil, fmt.Errorf("invalid foreign-key position for %q", name)
		}
		if len(result) == 0 || result[len(result)-1].Name != name || result[len(result)-1].ToSchema != toSchema || result[len(result)-1].ToTable != toTable {
			result = append(result, erd.ForeignKey{Name: name, FromSchema: table.Schema, FromTable: table.Name, ToSchema: toSchema, ToTable: toTable})
		}
		key := &result[len(result)-1]
		if len(key.Pairs)+1 != position {
			return nil, fmt.Errorf("foreign-key columns out of order for %q", name)
		}
		key.Pairs = append(key.Pairs, erd.ColumnPair{From: from, To: to})
	}
	return result, rows.Err()
}

func (c erdCatalog) sqliteForeignKeys(ctx context.Context, database string, table erd.Table, tables []erd.Table) ([]erd.ForeignKey, error) {
	query := "PRAGMA foreign_key_list('" + strings.ReplaceAll(table.Name, "'", "''") + "')"
	resultRows, err := c.query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer resultRows.Close()
	rows, err := scanERDRows(resultRows)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errors.New("missing SQLite foreign-key headers")
	}
	type row struct {
		id, seq           int
		toTable, from, to string
	}
	var parsed []row
	for _, values := range rows[1:] {
		if len(values) < 5 {
			return nil, errors.New("short SQLite foreign-key row")
		}
		id, e1 := strconv.Atoi(values[0])
		seq, e2 := strconv.Atoi(values[1])
		if e1 != nil || e2 != nil {
			return nil, errors.New("invalid SQLite foreign-key ordinal")
		}
		parsed = append(parsed, row{id, seq, values[2], values[3], values[4]})
	}
	sort.Slice(parsed, func(i, j int) bool {
		if parsed[i].id == parsed[j].id {
			return parsed[i].seq < parsed[j].seq
		}
		return parsed[i].id < parsed[j].id
	})
	var result []erd.ForeignKey
	lastID := -1
	for _, r := range parsed {
		if r.id != lastID {
			result = append(result, erd.ForeignKey{Name: fmt.Sprintf("fk_%s_%d", table.Name, r.id), FromTable: table.Name, ToTable: r.toTable})
			lastID = r.id
		}
		key := &result[len(result)-1]
		if len(key.Pairs) != r.seq {
			return nil, fmt.Errorf("SQLite foreign-key columns out of order for %q", key.Name)
		}
		to := r.to
		if to == "" || strings.EqualFold(to, "NULL") {
			for _, target := range tables {
				if target.Name == r.toTable {
					if r.seq < len(target.PrimaryKey) {
						to = target.PrimaryKey[r.seq]
					}
					break
				}
			}
		}
		key.Pairs = append(key.Pairs, erd.ColumnPair{From: r.from, To: to})
	}
	return result, nil
}
