package erd

import (
	"fmt"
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
