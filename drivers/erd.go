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
func (db *Postgres) GetERDNeighborhood(ctx context.Context, database string, table erd.TableRef) (erd.Schema, error) {
	conn, closeConn, err := db.connectionFor(contextOrBackground(ctx), database)
	if err != nil {
		return erd.Schema{}, err
	}
	if closeConn {
		defer conn.Close()
	}
	catalog := erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return conn.QueryContext(ctx, q, args...)
	}, DriverPostgres}
	return catalog.loadNeighborhood(ctx, database, table)
}
func (db *MySQL) GetERDSchema(ctx context.Context, database string) (erd.Schema, error) {
	return (erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return db.Connection.QueryContext(ctx, q, args...)
	}, DriverMySQL}).load(ctx, database)
}
func (db *MySQL) GetERDNeighborhood(ctx context.Context, database string, table erd.TableRef) (erd.Schema, error) {
	catalog := erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return db.Connection.QueryContext(ctx, q, args...)
	}, DriverMySQL}
	return catalog.loadNeighborhood(ctx, database, table)
}
func (db *SQLite) GetERDSchema(ctx context.Context, database string) (erd.Schema, error) {
	return (erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return db.Connection.QueryContext(ctx, q, args...)
	}, DriverSqlite}).load(ctx, database)
}
func (db *SQLite) GetERDNeighborhood(ctx context.Context, database string, table erd.TableRef) (erd.Schema, error) {
	catalog := erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return db.Connection.QueryContext(ctx, q, args...)
	}, DriverSqlite}
	return catalog.loadNeighborhood(ctx, database, table)
}
func (db *MSSQL) GetERDSchema(ctx context.Context, database string) (erd.Schema, error) {
	return (erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return db.Connection.QueryContext(ctx, db.catalogQuery(database, q), args...)
	}, DriverMSSQL}).load(ctx, database)
}
func (db *MSSQL) GetERDNeighborhood(ctx context.Context, database string, table erd.TableRef) (erd.Schema, error) {
	catalog := erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return db.Connection.QueryContext(ctx, db.catalogQuery(database, q), args...)
	}, DriverMSSQL}
	return catalog.loadNeighborhood(ctx, database, table)
}
func (db *ClickHouse) GetERDSchema(ctx context.Context, database string) (erd.Schema, error) {
	return (erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return db.Connection.QueryContext(ctx, q, args...)
	}, DriverClickHouse}).load(ctx, database)
}
func (db *ClickHouse) GetERDNeighborhood(ctx context.Context, database string, table erd.TableRef) (erd.Schema, error) {
	catalog := erdCatalog{db, func(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
		return db.Connection.QueryContext(ctx, q, args...)
	}, DriverClickHouse}
	return catalog.loadNeighborhood(ctx, database, table)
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
	schemas := make([]string, 0, len(groups))
	for name := range groups {
		schemas = append(schemas, name)
	}
	sort.Strings(schemas)
	refs := make([]erd.TableRef, 0, total)
	for _, schema := range schemas {
		names := append([]string(nil), groups[schema]...)
		sort.Strings(names)
		tableSchema := schema
		if c.provider == DriverSqlite || c.provider == DriverClickHouse {
			tableSchema = ""
		}
		for _, name := range names {
			refs = append(refs, erd.TableRef{Schema: tableSchema, Name: name})
		}
	}
	if err := ctx.Err(); err != nil {
		return erd.Schema{}, err
	}
	tables, err := c.loadSchemaTables(ctx, database, refs)
	if err != nil {
		return erd.Schema{}, err
	}
	result.Tables = tables
	if c.provider != DriverClickHouse && len(tables) > 0 {
		keys, err := c.schemaForeignKeys(ctx, database, tables)
		if err != nil {
			return erd.Schema{}, err
		}
		result.ForeignKeys = keys
	}
	return result, nil
}

func (c erdCatalog) loadTable(ctx context.Context, database string, ref erd.TableRef) (erd.Table, error) {
	lookup := ref.Name
	if c.provider == DriverPostgres || c.provider == DriverMSSQL {
		lookup = ref.Schema + "." + ref.Name
	}
	rows, err := c.tableColumns(ctx, database, ref.Schema, ref.Name)
	if err != nil {
		return erd.Table{}, fmt.Errorf("columns for %s: %w", lookup, err)
	}
	table := erd.Table{Schema: ref.Schema, Name: ref.Name}
	table.Columns, err = erdColumns(c.provider, rows)
	if err != nil {
		return erd.Table{}, fmt.Errorf("columns for %s: %w", lookup, err)
	}
	table.PrimaryKey, err = c.primaryKey(ctx, database, ref.Schema, ref.Name, lookup, rows)
	if err != nil {
		return erd.Table{}, err
	}
	table.UniqueConstraints, err = c.uniqueConstraints(ctx, database, ref.Schema, ref.Name)
	if err != nil {
		return erd.Table{}, fmt.Errorf("unique constraints for %s: %w", lookup, err)
	}
	table.KeysKnown = true
	return table, nil
}

func (c erdCatalog) loadNeighborhood(ctx context.Context, database string, root erd.TableRef) (erd.Schema, error) {
	ctx = contextOrBackground(ctx)
	if database == "" || root.Name == "" {
		return erd.Schema{}, errors.New("database and table names are required")
	}
	if c.provider == DriverMySQL {
		root.Schema = database
	}
	if c.provider == DriverSqlite || c.provider == DriverClickHouse {
		root.Schema = ""
	}
	if err := ctx.Err(); err != nil {
		return erd.Schema{}, err
	}
	center, err := c.loadTable(ctx, database, root)
	if err != nil {
		return erd.Schema{}, err
	}
	result := erd.Schema{Database: database, Tables: []erd.Table{center}}
	if c.provider == DriverClickHouse {
		return result, nil
	}
	outgoing, err := c.foreignKeys(ctx, database, center, nil)
	if err != nil {
		return erd.Schema{}, fmt.Errorf("foreign keys for %s: %w", erd.Qualified(root.Schema, root.Name), err)
	}
	incoming, err := c.incomingForeignKeys(ctx, database, root)
	if err != nil {
		return erd.Schema{}, fmt.Errorf("referencing foreign keys for %s: %w", erd.Qualified(root.Schema, root.Name), err)
	}
	seenForeignKeys := make(map[string]bool, len(outgoing)+len(incoming))
	for _, key := range append(outgoing, incoming...) {
		identity := erdForeignKeyIdentity(key)
		if seenForeignKeys[identity] {
			continue
		}
		seenForeignKeys[identity] = true
		result.ForeignKeys = append(result.ForeignKeys, key)
	}
	refs := map[string]erd.TableRef{erdRefKey(root): root}
	for _, fk := range result.ForeignKeys {
		refs[erdRefKey(erd.TableRef{Schema: fk.FromSchema, Name: fk.FromTable})] = erd.TableRef{Schema: fk.FromSchema, Name: fk.FromTable}
		refs[erdRefKey(erd.TableRef{Schema: fk.ToSchema, Name: fk.ToTable})] = erd.TableRef{Schema: fk.ToSchema, Name: fk.ToTable}
	}
	if len(refs) > maxERDTables {
		return erd.Schema{}, fmt.Errorf("ERD neighborhood exceeds %d tables", maxERDTables)
	}
	keys := make([]string, 0, len(refs))
	for key := range refs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result.Tables = result.Tables[:0]
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return erd.Schema{}, err
		}
		table, err := c.loadTable(ctx, database, refs[key])
		if err != nil {
			return erd.Schema{}, err
		}
		result.Tables = append(result.Tables, table)
	}
	if err := result.Validate(); err != nil {
		return erd.Schema{}, err
	}
	return result, nil
}

func erdRefKey(ref erd.TableRef) string { return ref.Schema + "\x00" + ref.Name }

func erdMySQLSchema(database, schema string) string {
	if schema != "" {
		return schema
	}
	return database
}

func erdForeignKeyIdentity(key erd.ForeignKey) string {
	identity := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s", key.FromSchema, key.FromTable, key.Name, key.ToSchema, key.ToTable)
	for _, pair := range key.Pairs {
		identity += fmt.Sprintf("\x00%s\x00%s", pair.From, pair.To)
	}
	return identity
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
				switch v {
				case "0":
					col.Nullable, col.NullabilityKnown = true, true
				case "1":
					col.Nullable, col.NullabilityKnown = false, true
				}
			} else {
				switch v {
				case "YES", "TRUE", "1":
					col.Nullable, col.NullabilityKnown = true, true
				case "NO", "FALSE", "0":
					col.Nullable, col.NullabilityKnown = false, true
				}
			}
		} else if provider == DriverClickHouse {
			col.Nullable = strings.HasPrefix(strings.TrimSpace(strings.ToLower(col.Type)), "nullable(")
			col.NullabilityKnown = true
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
		args = []any{erdMySQLSchema(database, schema), name}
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

func scanERDRowsAndClose(rows *sql.Rows) ([][]string, error) {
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
		rows, err := c.query(ctx, `SELECT COLUMN_NAME FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA=? AND TABLE_NAME=? AND CONSTRAINT_NAME='PRIMARY' ORDER BY ORDINAL_POSITION`, erdMySQLSchema(database, schema), name)
		return firstColumn(rows, err)
	case DriverSqlite:
		return sqlitePrimaryKeyFromColumns(columns)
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

func sqlitePrimaryKeyFromColumns(columns [][]string) ([]string, error) {
	if len(columns) == 0 {
		return nil, errors.New("missing column headers")
	}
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
		if idx >= len(r) || nameIdx >= len(r) {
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

func (c erdCatalog) uniqueConstraints(ctx context.Context, database, schema, table string) ([]erd.UniqueConstraint, error) {
	if c.provider == DriverClickHouse {
		return nil, nil
	}
	if c.provider == DriverSqlite {
		return c.sqliteUniqueConstraints(ctx, table)
	}
	var query string
	var args []any
	switch c.provider {
	case DriverPostgres:
		query = `SELECT i.relname,a.attname,k.ord::integer FROM pg_class t JOIN pg_namespace s ON s.oid=t.relnamespace JOIN pg_index ix ON ix.indrelid=t.oid JOIN pg_class i ON i.oid=ix.indexrelid JOIN LATERAL unnest(ix.indkey) WITH ORDINALITY AS k(attnum,ord) ON k.ord<=ix.indnkeyatts JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=k.attnum WHERE s.nspname=$1 AND t.relname=$2 AND ix.indisunique AND NOT ix.indisprimary AND ix.indisvalid AND ix.indisready AND ix.indpred IS NULL AND NOT EXISTS (SELECT 1 FROM unnest(ix.indkey) WITH ORDINALITY AS keycol(attnum,ord) WHERE keycol.ord<=ix.indnkeyatts AND keycol.attnum<=0) ORDER BY i.relname,k.ord`
		args = []any{schema, table}
	case DriverMySQL:
		query = `SELECT tc.CONSTRAINT_NAME,kcu.COLUMN_NAME,kcu.ORDINAL_POSITION FROM information_schema.TABLE_CONSTRAINTS tc JOIN information_schema.KEY_COLUMN_USAGE kcu ON kcu.CONSTRAINT_SCHEMA=tc.CONSTRAINT_SCHEMA AND kcu.CONSTRAINT_NAME=tc.CONSTRAINT_NAME AND kcu.TABLE_SCHEMA=tc.TABLE_SCHEMA AND kcu.TABLE_NAME=tc.TABLE_NAME WHERE tc.CONSTRAINT_TYPE='UNIQUE' AND tc.TABLE_SCHEMA=? AND tc.TABLE_NAME=? ORDER BY tc.CONSTRAINT_NAME,kcu.ORDINAL_POSITION`
		args = []any{erdMySQLSchema(database, schema), table}
	case DriverMSSQL:
		query = `SELECT i.name,c.name,ic.key_ordinal FROM sys.indexes i JOIN sys.tables t ON t.object_id=i.object_id JOIN sys.schemas s ON s.schema_id=t.schema_id JOIN sys.index_columns ic ON ic.object_id=i.object_id AND ic.index_id=i.index_id JOIN sys.columns c ON c.object_id=ic.object_id AND c.column_id=ic.column_id WHERE i.is_unique=1 AND i.is_primary_key=0 AND i.is_disabled=0 AND i.has_filter=0 AND ic.is_included_column=0 AND ic.key_ordinal>0 AND s.name=@p1 AND t.name=@p2 ORDER BY i.name,ic.key_ordinal`
		args = []any{schema, table}
	default:
		return nil, fmt.Errorf("unsupported ERD provider %q", c.provider)
	}
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanUniqueConstraints(rows)
}

func scanUniqueConstraints(rows *sql.Rows) ([]erd.UniqueConstraint, error) {
	var result []erd.UniqueConstraint
	for rows.Next() {
		var name, column string
		var position int
		if err := rows.Scan(&name, &column, &position); err != nil {
			return nil, err
		}
		if position < 1 || column == "" {
			return nil, fmt.Errorf("invalid unique-key column position for %q", name)
		}
		if len(result) == 0 || result[len(result)-1].Name != name {
			result = append(result, erd.UniqueConstraint{Name: name})
		}
		key := &result[len(result)-1]
		if len(key.Columns)+1 != position {
			return nil, fmt.Errorf("unique-key columns out of order for %q", name)
		}
		key.Columns = append(key.Columns, column)
	}
	return result, rows.Err()
}

func (c erdCatalog) sqliteUniqueConstraints(ctx context.Context, table string) ([]erd.UniqueConstraint, error) {
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	rows, err := c.query(ctx, "PRAGMA index_list("+quote(table)+")")
	if err != nil {
		return nil, err
	}
	indexRows, err := scanERDRowsAndClose(rows)
	if err != nil {
		return nil, err
	}
	if len(indexRows) == 0 {
		return nil, errors.New("missing SQLite index-list headers")
	}
	header := func(name string) int {
		for index, value := range indexRows[0] {
			if strings.EqualFold(value, name) {
				return index
			}
		}
		return -1
	}
	nameIndex, uniqueIndex := header("name"), header("unique")
	originIndex, partialIndex := header("origin"), header("partial")
	if nameIndex < 0 || uniqueIndex < 0 {
		return nil, errors.New("missing SQLite index-list metadata")
	}
	var result []erd.UniqueConstraint
	for _, row := range indexRows[1:] {
		if nameIndex >= len(row) || uniqueIndex >= len(row) || row[uniqueIndex] != "1" {
			continue
		}
		if originIndex >= 0 && originIndex < len(row) && row[originIndex] == "pk" {
			continue
		}
		if partialIndex >= 0 && partialIndex < len(row) && row[partialIndex] != "0" {
			continue
		}
		indexName := row[nameIndex]
		infoRows, err := c.query(ctx, "PRAGMA index_info("+quote(indexName)+")")
		if err != nil {
			return nil, err
		}
		info, scanErr := scanERDRowsAndClose(infoRows)
		if scanErr != nil {
			return nil, scanErr
		}
		if len(info) == 0 {
			return nil, errors.New("missing SQLite index-info headers")
		}
		seqIndex, columnIndex := -1, -1
		for i, value := range info[0] {
			if strings.EqualFold(value, "seqno") {
				seqIndex = i
			}
			if strings.EqualFold(value, "name") {
				columnIndex = i
			}
		}
		if seqIndex < 0 || columnIndex < 0 {
			return nil, errors.New("missing SQLite index-info metadata")
		}
		type indexedColumn struct {
			position int
			name     string
		}
		columns := make([]indexedColumn, 0, len(info)-1)
		for _, infoRow := range info[1:] {
			if seqIndex >= len(infoRow) || columnIndex >= len(infoRow) || infoRow[columnIndex] == "" {
				columns = nil // Expression indexes are not a provable column key.
				break
			}
			position, err := strconv.Atoi(infoRow[seqIndex])
			if err != nil {
				return nil, fmt.Errorf("invalid SQLite unique-key column position: %w", err)
			}
			columns = append(columns, indexedColumn{position: position, name: infoRow[columnIndex]})
		}
		if len(columns) > 0 {
			sort.Slice(columns, func(i, j int) bool { return columns[i].position < columns[j].position })
			unique := erd.UniqueConstraint{Name: indexName, Columns: make([]string, len(columns))}
			for i, column := range columns {
				unique.Columns[i] = column.name
			}
			result = append(result, unique)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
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
		query = `SELECT CONSTRAINT_NAME,COLUMN_NAME,REFERENCED_TABLE_SCHEMA,REFERENCED_TABLE_NAME,REFERENCED_COLUMN_NAME,ORDINAL_POSITION FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA=? AND TABLE_NAME=? AND REFERENCED_TABLE_SCHEMA=? AND REFERENCED_TABLE_NAME IS NOT NULL ORDER BY CONSTRAINT_NAME,ORDINAL_POSITION`
		schema := erdMySQLSchema(database, table.Schema)
		args = []any{schema, table.Name, schema}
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

func (c erdCatalog) incomingForeignKeys(ctx context.Context, database string, target erd.TableRef) ([]erd.ForeignKey, error) {
	if c.provider == DriverClickHouse {
		return nil, nil
	}
	if c.provider == DriverSqlite {
		groups, err := c.listTables(ctx, database)
		if err != nil {
			return nil, err
		}
		var result []erd.ForeignKey
		for _, names := range groups {
			for _, name := range names {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				source := erd.Table{Schema: "", Name: name}
				keys, err := c.foreignKeys(ctx, database, source, nil)
				if err != nil {
					return nil, err
				}
				for _, key := range keys {
					if key.ToTable == target.Name {
						result = append(result, key)
					}
				}
			}
		}
		return result, nil
	}
	var query string
	var args []any
	switch c.provider {
	case DriverPostgres:
		query = `SELECT k.conname,a.attname,n.nspname,t.relname,rn.nspname,rt.relname,ra.attname,x.pos FROM pg_constraint k JOIN pg_class t ON t.oid=k.conrelid JOIN pg_namespace n ON n.oid=t.relnamespace JOIN pg_class rt ON rt.oid=k.confrelid JOIN pg_namespace rn ON rn.oid=rt.relnamespace JOIN LATERAL unnest(k.conkey,k.confkey) WITH ORDINALITY AS x(src,dst,pos) ON true JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=x.src JOIN pg_attribute ra ON ra.attrelid=rt.oid AND ra.attnum=x.dst WHERE k.contype='f' AND rn.nspname=$1 AND rt.relname=$2 ORDER BY n.nspname,t.relname,k.oid,x.pos`
		args = []any{target.Schema, target.Name}
	case DriverMySQL:
		query = `SELECT CONSTRAINT_NAME,COLUMN_NAME,TABLE_SCHEMA,TABLE_NAME,REFERENCED_TABLE_SCHEMA,REFERENCED_TABLE_NAME,REFERENCED_COLUMN_NAME,ORDINAL_POSITION FROM information_schema.KEY_COLUMN_USAGE WHERE REFERENCED_TABLE_SCHEMA=? AND REFERENCED_TABLE_NAME=? AND TABLE_SCHEMA=? ORDER BY TABLE_SCHEMA,TABLE_NAME,CONSTRAINT_NAME,ORDINAL_POSITION`
		schema := erdMySQLSchema(database, target.Schema)
		args = []any{schema, target.Name, schema}
	case DriverMSSQL:
		query = `SELECT fk.name,c.name,s.name,t.name,rs.name,rt.name,rc.name,fkc.constraint_column_id FROM sys.foreign_keys fk JOIN sys.foreign_key_columns fkc ON fkc.constraint_object_id=fk.object_id JOIN sys.tables t ON t.object_id=fk.parent_object_id JOIN sys.schemas s ON s.schema_id=t.schema_id JOIN sys.tables rt ON rt.object_id=fk.referenced_object_id JOIN sys.schemas rs ON rs.schema_id=rt.schema_id JOIN sys.columns c ON c.object_id=fkc.parent_object_id AND c.column_id=fkc.parent_column_id JOIN sys.columns rc ON rc.object_id=fkc.referenced_object_id AND rc.column_id=fkc.referenced_column_id WHERE rs.name=@p1 AND rt.name=@p2 ORDER BY s.name,t.name,fk.object_id,fkc.constraint_column_id`
		args = []any{target.Schema, target.Name}
	default:
		return nil, fmt.Errorf("unsupported ERD provider %q", c.provider)
	}
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type keyID struct{ schema, table, name, toSchema, toTable string }
	var result []erd.ForeignKey
	var last keyID
	for rows.Next() {
		var id keyID
		var from, to string
		var position int
		if err := rows.Scan(&id.name, &from, &id.schema, &id.table, &id.toSchema, &id.toTable, &to, &position); err != nil {
			return nil, err
		}
		if position < 1 {
			return nil, fmt.Errorf("invalid foreign-key position for %q", id.name)
		}
		if len(result) == 0 || id != last {
			result = append(result, erd.ForeignKey{Name: id.name, FromSchema: id.schema, FromTable: id.table, ToSchema: id.toSchema, ToTable: id.toTable})
			last = id
		}
		key := &result[len(result)-1]
		if len(key.Pairs)+1 != position {
			return nil, fmt.Errorf("foreign-key columns out of order for %q", id.name)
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
	primaryKeys := make(map[string][]string)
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
			lookupKey := r.toTable
			for _, target := range tables {
				if target.Name == r.toTable {
					primaryKeys[lookupKey] = target.PrimaryKey
					break
				}
			}
			primary, loaded := primaryKeys[lookupKey]
			if !loaded {
				columns, err := c.tableColumns(ctx, database, "", r.toTable)
				if err != nil {
					return nil, err
				}
				primary, err = c.primaryKey(ctx, database, "", r.toTable, r.toTable, columns)
				if err != nil {
					return nil, err
				}
				primaryKeys[lookupKey] = primary
			}
			if r.seq < len(primary) {
				to = primary[r.seq]
			}
		}
		key.Pairs = append(key.Pairs, erd.ColumnPair{From: r.from, To: to})
	}
	return result, nil
}
