package drivers

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/jorgerojas26/lazysql/internal/erd"
)

func (c erdCatalog) loadSchemaTables(ctx context.Context, database string, refs []erd.TableRef) ([]erd.Table, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	columns, err := c.bulkColumns(ctx, database, refs)
	if err != nil {
		return nil, err
	}
	primaryKeys := map[string][]string{}
	uniqueConstraints := map[string][]erd.UniqueConstraint{}
	switch c.provider {
	case DriverClickHouse:
	case DriverSqlite:
		for _, ref := range refs {
			key, err := sqlitePrimaryKeyFromColumns(columns[erdRefKey(ref)])
			if err != nil {
				return nil, fmt.Errorf("primary key for %s: %w", ref.Name, err)
			}
			primaryKeys[erdRefKey(ref)] = key
		}
		uniqueConstraints, err = c.bulkSQLiteUniqueConstraints(ctx)
		if err != nil {
			return nil, err
		}
	default:
		primaryKeys, err = c.bulkPrimaryKeys(ctx, database)
		if err != nil {
			return nil, err
		}
		uniqueConstraints, err = c.bulkUniqueConstraints(ctx, database)
		if err != nil {
			return nil, err
		}
	}
	tables := make([]erd.Table, 0, len(refs))
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lookup := ref.Name
		if c.provider == DriverPostgres || c.provider == DriverMSSQL {
			lookup = ref.Schema + "." + ref.Name
		}
		cols, err := erdColumns(c.provider, columns[erdRefKey(ref)])
		if err != nil {
			return nil, fmt.Errorf("columns for %s: %w", lookup, err)
		}
		key := erdRefKey(ref)
		tables = append(tables, erd.Table{
			Schema:            ref.Schema,
			Name:              ref.Name,
			Columns:           cols,
			PrimaryKey:        primaryKeys[key],
			UniqueConstraints: uniqueConstraints[key],
			KeysKnown:         true,
		})
	}
	return tables, nil
}

func (c erdCatalog) bulkColumns(ctx context.Context, database string, refs []erd.TableRef) (map[string][][]string, error) {
	if c.provider == DriverClickHouse {
		return c.bulkClickHouseColumns(ctx, database, refs)
	}
	if bulk, ok := c.driver.(BulkTableColumnLoader); ok {
		names := make([]string, len(refs))
		for i, ref := range refs {
			if c.provider == DriverPostgres || c.provider == DriverMSSQL {
				names[i] = ref.Schema + "." + ref.Name
			} else {
				names[i] = ref.Name
			}
		}
		results, err := bulk.GetTableColumnsBulk(ctx, database, names)
		if err != nil {
			return nil, fmt.Errorf("table columns: %w", err)
		}
		columns := make(map[string][][]string, len(refs))
		for _, ref := range refs {
			key := ref.Name
			if c.provider == DriverPostgres || c.provider == DriverMSSQL {
				key = ref.Schema + "." + ref.Name
			}
			rows, found := lookupERDBulkRows(results, key)
			if !found {
				return nil, fmt.Errorf("columns for %s: missing bulk metadata", erd.Qualified(ref.Schema, ref.Name))
			}
			columns[erdRefKey(ref)] = rows
		}
		return columns, nil
	}
	columns := make(map[string][][]string, len(refs))
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rows, err := c.tableColumns(ctx, database, ref.Schema, ref.Name)
		if err != nil {
			return nil, fmt.Errorf("columns for %s: %w", erd.Qualified(ref.Schema, ref.Name), err)
		}
		columns[erdRefKey(ref)] = rows
	}
	return columns, nil
}

func lookupERDBulkRows(results map[string][][]string, key string) ([][]string, bool) {
	if rows, ok := results[key]; ok {
		return rows, true
	}
	lower := strings.ToLower(key)
	for existing, rows := range results {
		if strings.ToLower(existing) == lower {
			return rows, true
		}
	}
	return nil, false
}

func (c erdCatalog) bulkClickHouseColumns(ctx context.Context, database string, refs []erd.TableRef) (map[string][][]string, error) {
	columns := make(map[string][][]string, len(refs))
	for _, ref := range refs {
		columns[erdRefKey(ref)] = [][]string{{"name", "type"}}
	}
	rows, err := c.query(ctx, `SELECT table,name,type FROM system.columns WHERE database=? ORDER BY table,position`, database)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	scanned, err := scanERDRows(rows)
	if err != nil {
		return nil, err
	}
	if len(scanned) == 0 {
		return nil, errors.New("missing ClickHouse column headers")
	}
	for _, row := range scanned[1:] {
		if len(row) < 3 {
			return nil, errors.New("short ClickHouse column metadata row")
		}
		key := erdRefKey(erd.TableRef{Name: row[0]})
		if header, ok := columns[key]; ok {
			columns[key] = append(header, []string{row[1], row[2]})
		}
	}
	return columns, nil
}

func (c erdCatalog) bulkPrimaryKeys(ctx context.Context, database string) (map[string][]string, error) {
	var query string
	var args []any
	switch c.provider {
	case DriverPostgres:
		query = `SELECT n.nspname,t.relname,a.attname,x.pos FROM pg_constraint k JOIN pg_class t ON t.oid=k.conrelid JOIN pg_namespace n ON n.oid=t.relnamespace JOIN LATERAL unnest(k.conkey) WITH ORDINALITY AS x(attnum,pos) ON true JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=x.attnum WHERE k.contype='p' AND n.nspname NOT IN ('pg_catalog','information_schema') ORDER BY n.nspname,t.relname,x.pos`
	case DriverMySQL:
		query = `SELECT TABLE_SCHEMA,TABLE_NAME,COLUMN_NAME,ORDINAL_POSITION FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA=? AND CONSTRAINT_NAME='PRIMARY' ORDER BY TABLE_SCHEMA,TABLE_NAME,ORDINAL_POSITION`
		args = []any{database}
	case DriverMSSQL:
		query = `SELECT s.name,t.name,col.name,ic.key_ordinal FROM sys.key_constraints k JOIN sys.tables t ON t.object_id=k.parent_object_id JOIN sys.schemas s ON s.schema_id=t.schema_id JOIN sys.index_columns ic ON ic.object_id=t.object_id AND ic.index_id=k.unique_index_id JOIN sys.columns col ON col.object_id=t.object_id AND col.column_id=ic.column_id WHERE k.type='PK' ORDER BY s.name,t.name,ic.key_ordinal`
	default:
		return map[string][]string{}, nil
	}
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string][]string{}
	for rows.Next() {
		var schema, table, column string
		var position int
		if err := rows.Scan(&schema, &table, &column, &position); err != nil {
			return nil, err
		}
		if position < 1 || column == "" {
			return nil, fmt.Errorf("invalid primary-key column for %s", erd.Qualified(schema, table))
		}
		key := erdRefKey(erd.TableRef{Schema: schema, Name: table})
		result[key] = append(result[key], column)
	}
	return result, rows.Err()
}

func (c erdCatalog) bulkUniqueConstraints(ctx context.Context, database string) (map[string][]erd.UniqueConstraint, error) {
	var query string
	var args []any
	switch c.provider {
	case DriverPostgres:
		query = `SELECT s.nspname,t.relname,i.relname,a.attname,k.ord::integer FROM pg_class t JOIN pg_namespace s ON s.oid=t.relnamespace JOIN pg_index ix ON ix.indrelid=t.oid JOIN pg_class i ON i.oid=ix.indexrelid JOIN LATERAL unnest(ix.indkey) WITH ORDINALITY AS k(attnum,ord) ON k.ord<=ix.indnkeyatts JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=k.attnum WHERE ix.indisunique AND NOT ix.indisprimary AND ix.indisvalid AND ix.indisready AND ix.indpred IS NULL AND s.nspname NOT IN ('pg_catalog','information_schema') AND NOT EXISTS (SELECT 1 FROM unnest(ix.indkey) WITH ORDINALITY AS keycol(attnum,ord) WHERE keycol.ord<=ix.indnkeyatts AND keycol.attnum<=0) ORDER BY s.nspname,t.relname,i.relname,k.ord`
	case DriverMySQL:
		query = `SELECT tc.TABLE_SCHEMA,tc.TABLE_NAME,tc.CONSTRAINT_NAME,kcu.COLUMN_NAME,kcu.ORDINAL_POSITION FROM information_schema.TABLE_CONSTRAINTS tc JOIN information_schema.KEY_COLUMN_USAGE kcu ON kcu.CONSTRAINT_SCHEMA=tc.CONSTRAINT_SCHEMA AND kcu.CONSTRAINT_NAME=tc.CONSTRAINT_NAME AND kcu.TABLE_SCHEMA=tc.TABLE_SCHEMA AND kcu.TABLE_NAME=tc.TABLE_NAME WHERE tc.CONSTRAINT_TYPE='UNIQUE' AND tc.TABLE_SCHEMA=? ORDER BY tc.TABLE_SCHEMA,tc.TABLE_NAME,tc.CONSTRAINT_NAME,kcu.ORDINAL_POSITION`
		args = []any{database}
	case DriverMSSQL:
		query = `SELECT s.name,t.name,i.name,c.name,ic.key_ordinal FROM sys.indexes i JOIN sys.tables t ON t.object_id=i.object_id JOIN sys.schemas s ON s.schema_id=t.schema_id JOIN sys.index_columns ic ON ic.object_id=i.object_id AND ic.index_id=i.index_id JOIN sys.columns c ON c.object_id=ic.object_id AND c.column_id=ic.column_id WHERE i.is_unique=1 AND i.is_primary_key=0 AND i.is_disabled=0 AND i.has_filter=0 AND ic.is_included_column=0 AND ic.key_ordinal>0 ORDER BY s.name,t.name,i.name,ic.key_ordinal`
	default:
		return map[string][]erd.UniqueConstraint{}, nil
	}
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string][]erd.UniqueConstraint{}
	for rows.Next() {
		var schema, table, name, column string
		var position int
		if err := rows.Scan(&schema, &table, &name, &column, &position); err != nil {
			return nil, err
		}
		if position < 1 || column == "" {
			return nil, fmt.Errorf("invalid unique-key column position for %q", name)
		}
		key := erdRefKey(erd.TableRef{Schema: schema, Name: table})
		bucket := result[key]
		if len(bucket) == 0 || bucket[len(bucket)-1].Name != name {
			bucket = append(bucket, erd.UniqueConstraint{Name: name})
		}
		constraint := &bucket[len(bucket)-1]
		if len(constraint.Columns)+1 != position {
			return nil, fmt.Errorf("unique-key columns out of order for %q", name)
		}
		constraint.Columns = append(constraint.Columns, column)
		result[key] = bucket
	}
	return result, rows.Err()
}

type sqliteIndexColumn struct {
	position int
	name     string
}

func (c erdCatalog) bulkSQLiteUniqueConstraints(ctx context.Context) (map[string][]erd.UniqueConstraint, error) {
	query := `SELECT m.name,il.name,il."unique",il.origin,il.partial,ii.name,ii.seqno FROM sqlite_master AS m JOIN pragma_index_list(m.name) AS il JOIN pragma_index_info(il.name) AS ii WHERE m.type='table' AND m.name NOT LIKE 'sqlite_%' ORDER BY m.name,il.name,ii.seqno`
	rows, err := c.query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	scanned, err := scanERDRows(rows)
	if err != nil {
		return nil, err
	}
	result := map[string][]erd.UniqueConstraint{}
	type indexState struct {
		table, name, unique, origin, partial string
		columns                              []sqliteIndexColumn
		invalid                              bool
	}
	var current *indexState
	flush := func() error {
		if current == nil {
			return nil
		}
		if current.unique == "1" && current.origin != "pk" && current.partial == "0" && !current.invalid && len(current.columns) > 0 {
			sort.Slice(current.columns, func(i, j int) bool { return current.columns[i].position < current.columns[j].position })
			constraint := erd.UniqueConstraint{Name: current.name, Columns: make([]string, len(current.columns))}
			for i, column := range current.columns {
				constraint.Columns[i] = column.name
			}
			key := erdRefKey(erd.TableRef{Name: current.table})
			result[key] = append(result[key], constraint)
		}
		current = nil
		return nil
	}
	for _, row := range scanned[1:] {
		if len(row) < 7 {
			return nil, errors.New("short SQLite index metadata row")
		}
		if current == nil || current.table != row[0] || current.name != row[1] {
			if err := flush(); err != nil {
				return nil, err
			}
			current = &indexState{table: row[0], name: row[1], unique: row[2], origin: row[3], partial: row[4]}
		}
		if row[5] == "" {
			current.invalid = true
			continue
		}
		position, err := strconv.Atoi(row[6])
		if err != nil {
			return nil, fmt.Errorf("invalid SQLite unique-key column position: %w", err)
		}
		current.columns = append(current.columns, sqliteIndexColumn{position: position, name: row[5]})
	}
	if err := flush(); err != nil {
		return nil, err
	}
	for key := range result {
		sort.Slice(result[key], func(i, j int) bool { return result[key][i].Name < result[key][j].Name })
	}
	return result, nil
}

func (c erdCatalog) schemaForeignKeys(ctx context.Context, database string, tables []erd.Table) ([]erd.ForeignKey, error) {
	if c.provider == DriverSqlite {
		return c.bulkSQLiteForeignKeys(ctx, tables)
	}
	var query string
	var args []any
	switch c.provider {
	case DriverPostgres:
		query = `SELECT k.conname,a.attname,n.nspname,t.relname,rn.nspname,rt.relname,ra.attname,x.pos FROM pg_constraint k JOIN pg_class t ON t.oid=k.conrelid JOIN pg_namespace n ON n.oid=t.relnamespace JOIN pg_class rt ON rt.oid=k.confrelid JOIN pg_namespace rn ON rn.oid=rt.relnamespace JOIN LATERAL unnest(k.conkey,k.confkey) WITH ORDINALITY AS x(src,dst,pos) ON true JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=x.src JOIN pg_attribute ra ON ra.attrelid=rt.oid AND ra.attnum=x.dst WHERE k.contype='f' AND n.nspname NOT IN ('pg_catalog','information_schema') ORDER BY n.nspname,t.relname,k.oid,x.pos`
	case DriverMySQL:
		query = `SELECT CONSTRAINT_NAME,COLUMN_NAME,TABLE_SCHEMA,TABLE_NAME,REFERENCED_TABLE_SCHEMA,REFERENCED_TABLE_NAME,REFERENCED_COLUMN_NAME,ORDINAL_POSITION FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA=? AND REFERENCED_TABLE_SCHEMA=? AND REFERENCED_TABLE_NAME IS NOT NULL ORDER BY TABLE_SCHEMA,TABLE_NAME,CONSTRAINT_NAME,ORDINAL_POSITION`
		args = []any{database, database}
	case DriverMSSQL:
		query = `SELECT fk.name,c.name,s.name,t.name,rs.name,rt.name,rc.name,fkc.constraint_column_id FROM sys.foreign_keys fk JOIN sys.foreign_key_columns fkc ON fkc.constraint_object_id=fk.object_id JOIN sys.tables t ON t.object_id=fk.parent_object_id JOIN sys.schemas s ON s.schema_id=t.schema_id JOIN sys.tables rt ON rt.object_id=fk.referenced_object_id JOIN sys.schemas rs ON rs.schema_id=rt.schema_id JOIN sys.columns c ON c.object_id=fkc.parent_object_id AND c.column_id=fkc.parent_column_id JOIN sys.columns rc ON rc.object_id=fkc.referenced_object_id AND rc.column_id=fkc.referenced_column_id ORDER BY s.name,t.name,fk.object_id,fkc.constraint_column_id`
	default:
		return nil, nil
	}
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type keyID struct{ fromSchema, fromTable, name, toSchema, toTable string }
	var result []erd.ForeignKey
	var last keyID
	for rows.Next() {
		var id keyID
		var from, to string
		var position int
		if err := rows.Scan(&id.name, &from, &id.fromSchema, &id.fromTable, &id.toSchema, &id.toTable, &to, &position); err != nil {
			return nil, err
		}
		if position < 1 {
			return nil, fmt.Errorf("invalid foreign-key position for %q", id.name)
		}
		if len(result) == 0 || id != last {
			result = append(result, erd.ForeignKey{Name: id.name, FromSchema: id.fromSchema, FromTable: id.fromTable, ToSchema: id.toSchema, ToTable: id.toTable})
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

func (c erdCatalog) bulkSQLiteForeignKeys(ctx context.Context, tables []erd.Table) ([]erd.ForeignKey, error) {
	query := `SELECT m.name,fkl.id,fkl.seq,fkl."table",fkl."from",fkl."to" FROM sqlite_master AS m JOIN pragma_foreign_key_list(m.name) AS fkl WHERE m.type='table' AND m.name NOT LIKE 'sqlite_%' ORDER BY m.name,fkl.id,fkl.seq`
	rows, err := c.query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	scanned, err := scanERDRows(rows)
	if err != nil {
		return nil, err
	}
	primaryKeys := make(map[string][]string, len(tables))
	for _, table := range tables {
		primaryKeys[table.Name] = table.PrimaryKey
	}
	type fkKey struct {
		table string
		id    int
	}
	type parsedRow struct {
		key      fkKey
		seq      int
		toTable  string
		from, to string
	}
	parsed := make([]parsedRow, 0, len(scanned)-1)
	for _, values := range scanned[1:] {
		if len(values) < 6 {
			return nil, errors.New("short SQLite foreign-key row")
		}
		id, err := strconv.Atoi(values[1])
		if err != nil {
			return nil, errors.New("invalid SQLite foreign-key ordinal")
		}
		seq, err := strconv.Atoi(values[2])
		if err != nil {
			return nil, errors.New("invalid SQLite foreign-key ordinal")
		}
		parsed = append(parsed, parsedRow{key: fkKey{values[0], id}, seq: seq, toTable: values[3], from: values[4], to: values[5]})
	}
	var result []erd.ForeignKey
	var last fkKey
	started := false
	for _, item := range parsed {
		if !started || item.key != last {
			result = append(result, erd.ForeignKey{Name: fmt.Sprintf("fk_%s_%d", item.key.table, item.key.id), FromTable: item.key.table, ToTable: item.toTable})
			last = item.key
			started = true
		}
		key := &result[len(result)-1]
		if len(key.Pairs) != item.seq {
			return nil, fmt.Errorf("SQLite foreign-key columns out of order for %q", key.Name)
		}
		to := item.to
		if to == "" || strings.EqualFold(to, "NULL") {
			if primary := primaryKeys[item.toTable]; item.seq < len(primary) {
				to = primary[item.seq]
			} else {
				to = ""
			}
		}
		key.Pairs = append(key.Pairs, erd.ColumnPair{From: item.from, To: to})
	}
	return result, nil
}
