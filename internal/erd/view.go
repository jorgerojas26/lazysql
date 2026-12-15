package erd

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ConnectedSchema returns the selected table and all tables directly
// connected to it by declared foreign keys. It does not infer joins.
func ConnectedSchema(schema Schema, tableSchema, tableName string) (Schema, error) {
	if err := schema.Validate(); err != nil {
		return Schema{}, err
	}
	center := tableSchema + "\x00" + tableName
	found := false
	selected := map[string]bool{center: true}
	for _, table := range schema.Tables {
		if tableKey(table) == center {
			found = true
			break
		}
	}
	if !found {
		return Schema{}, fmt.Errorf("table %s was not found in database metadata", Qualified(tableSchema, tableName))
	}
	for _, fk := range schema.ForeignKeys {
		from := fk.FromSchema + "\x00" + fk.FromTable
		to := fk.ToSchema + "\x00" + fk.ToTable
		if from == center || to == center {
			selected[from] = true
			selected[to] = true
		}
	}
	result := Schema{Database: schema.Database}
	for _, table := range schema.Tables {
		if selected[tableKey(table)] {
			result.Tables = append(result.Tables, table)
		}
	}
	for _, fk := range schema.ForeignKeys {
		if selected[fk.FromSchema+"\x00"+fk.FromTable] && selected[fk.ToSchema+"\x00"+fk.ToTable] {
			result.ForeignKeys = append(result.ForeignKeys, fk)
		}
	}
	return result, nil
}

// Render creates a deterministic, scrollable, terminal-friendly ERD view.
func Render(schema Schema) (string, error) {
	if err := schema.Validate(); err != nil {
		return "", err
	}
	tables := append([]Table(nil), schema.Tables...)
	sort.Slice(tables, func(i, j int) bool { return tableKey(tables[i]) < tableKey(tables[j]) })
	keys := append([]ForeignKey(nil), schema.ForeignKeys...)
	sort.Slice(keys, func(i, j int) bool { return foreignKeySort(keys[i]) < foreignKeySort(keys[j]) })
	var out strings.Builder
	fmt.Fprintf(&out, "DATABASE  %s\nTABLES    %d\n\n", quoted(schema.Database), len(tables))
	out.WriteString("ENTITIES\n")
	fkColumns := map[string]bool{}
	for _, fk := range keys {
		for _, pair := range fk.Pairs {
			fkColumns[fk.FromSchema+"\x00"+fk.FromTable+"\x00"+pair.From] = true
		}
	}
	for i, table := range tables {
		fmt.Fprintf(&out, "┌─ %s\n", qualifiedQuoted(table.Schema, table.Name))
		if len(table.Columns) == 0 {
			out.WriteString("│  (no visible columns)\n")
		}
		for _, column := range table.Columns {
			markers := make([]string, 0, 2)
			if contains(table.PrimaryKey, column.Name) {
				markers = append(markers, "PK")
			}
			if fkColumns[table.Schema+"\x00"+table.Name+"\x00"+column.Name] {
				markers = append(markers, "FK")
			}
			nullability := "NULL"
			if !column.Nullable {
				nullability = "NOT NULL"
			}
			if len(markers) > 0 {
				fmt.Fprintf(&out, "│  %-5s %-24s %s  %s\n", strings.Join(markers, ","), quoted(column.Name), column.Type, nullability)
			} else {
				fmt.Fprintf(&out, "│        %-24s %s  %s\n", quoted(column.Name), column.Type, nullability)
			}
		}
		out.WriteString("└────────────────────────\n")
		if i < len(tables)-1 {
			out.WriteByte('\n')
		}
	}
	out.WriteString("\nRELATIONSHIPS\n")
	if len(keys) == 0 {
		out.WriteString("No declared foreign keys in this scope.\n")
		return out.String(), nil
	}
	for _, fk := range keys {
		parentCardinality := "1"
		from := findTable(schema.Tables, fk.FromSchema, fk.FromTable)
		for _, pair := range fk.Pairs {
			for _, column := range from.Columns {
				if column.Name == pair.From && column.Nullable {
					parentCardinality = "0..1"
				}
			}
		}
		fmt.Fprintf(&out, "%s %s ──< 0..* %s  (%s)\n", qualifiedQuoted(fk.ToSchema, fk.ToTable), parentCardinality, qualifiedQuoted(fk.FromSchema, fk.FromTable), quoted(fk.Name))
		for _, pair := range fk.Pairs {
			fmt.Fprintf(&out, "    %s.%s  →  %s.%s\n", qualifiedQuoted(fk.FromSchema, fk.FromTable), quoted(pair.From), qualifiedQuoted(fk.ToSchema, fk.ToTable), quoted(pair.To))
		}
	}
	return out.String(), nil
}

func quoted(value string) string { return strconv.Quote(value) }
func qualifiedQuoted(schema, name string) string {
	if schema == "" {
		return quoted(name)
	}
	return quoted(schema) + "." + quoted(name)
}

func tableKey(table Table) string { return table.Schema + "\x00" + table.Name }
func foreignKeySort(key ForeignKey) string {
	return key.FromSchema + "\x00" + key.FromTable + "\x00" + key.Name + "\x00" + key.ToSchema + "\x00" + key.ToTable
}
func findTable(tables []Table, schema, name string) Table {
	for _, table := range tables {
		if table.Schema == schema && table.Name == name {
			return table
		}
	}
	return Table{}
}
func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
