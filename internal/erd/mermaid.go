package erd

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var attributeName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_\-\[\]()]*$`)
var attributeType = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_\-\[\]()]*$`)

// Mermaid renders a deterministic ER diagram. Unsafe identifiers receive a
// reversible hexadecimal name; original names remain in the Schema model.
func Mermaid(schema Schema) (string, error) {
	if err := schema.Validate(); err != nil {
		return "", err
	}
	tables := append([]Table(nil), schema.Tables...)
	sort.Slice(tables, func(i, j int) bool { return tableKey(tables[i]) < tableKey(tables[j]) })
	ids := make(map[string]string, len(tables))
	var out strings.Builder
	out.WriteString("erDiagram\n")
	for i, table := range tables {
		id := fmt.Sprintf("T%d", i+1)
		ids[tableKey(table)] = id
		alias := Qualified(table.Schema, table.Name)
		if strings.ContainsAny(alias, "\"\r\n") {
			alias = "x_" + hex.EncodeToString([]byte(alias))
		}
		if len(table.Columns) == 0 {
			fmt.Fprintf(&out, "    %s[\"%s\"]\n", id, alias)
			continue
		}
		fmt.Fprintf(&out, "    %s[\"%s\"] {\n", id, alias)
		pk := make(map[string]bool, len(table.PrimaryKey))
		for _, name := range table.PrimaryKey {
			pk[name] = true
		}
		fk := map[string]bool{}
		for _, key := range schema.ForeignKeys {
			if key.FromSchema == table.Schema && key.FromTable == table.Name {
				for _, pair := range key.Pairs {
					fk[pair.From] = true
				}
			}
		}
		used := map[string]bool{}
		for _, col := range table.Columns {
			typ := safeType(col.Type)
			name := safeAttribute(col.Name)
			for used[name] {
				name += "_"
			}
			used[name] = true
			keys := []string{}
			if pk[col.Name] {
				keys = append(keys, "PK")
			}
			if fk[col.Name] {
				keys = append(keys, "FK")
			}
			if len(keys) > 0 {
				fmt.Fprintf(&out, "        %s %s %s\n", typ, name, strings.Join(keys, ", "))
			} else {
				fmt.Fprintf(&out, "        %s %s\n", typ, name)
			}
		}
		out.WriteString("    }\n")
	}
	keys := append([]ForeignKey(nil), schema.ForeignKeys...)
	sort.Slice(keys, func(i, j int) bool { return foreignKeySort(keys[i]) < foreignKeySort(keys[j]) })
	for _, key := range keys {
		parent := ids[key.ToSchema+"\x00"+key.ToTable]
		child := ids[key.FromSchema+"\x00"+key.FromTable]
		// Each child row can match at most one parent because the FK is
		// declared. Nullability controls whether that match is optional. A
		// parent can have zero or more child rows unless another constraint
		// establishes a tighter bound.
		parentCardinality := "||"
		fromTable := findTable(schema.Tables, key.FromSchema, key.FromTable)
		for _, pair := range key.Pairs {
			for _, col := range fromTable.Columns {
				if col.Name == pair.From && col.Nullable {
					parentCardinality = "|o"
				}
			}
		}
		label := safeAttribute(key.Name)
		fmt.Fprintf(&out, "    %s %s..o{ %s : %s\n", parent, parentCardinality, child, label)
	}
	return out.String(), nil
}

func findTable(tables []Table, schema, name string) Table {
	for _, table := range tables {
		if table.Schema == schema && table.Name == name {
			return table
		}
	}
	return Table{}
}

func tableKey(t Table) string { return t.Schema + "\x00" + t.Name }
func foreignKeySort(f ForeignKey) string {
	return f.FromSchema + "\x00" + f.FromTable + "\x00" + f.Name + "\x00" + f.ToSchema + "\x00" + f.ToTable
}
func safeAttribute(s string) string {
	if s != "" && attributeName.MatchString(s) {
		return s
	}
	return "x_" + hex.EncodeToString([]byte(s))
}
func safeType(s string) string {
	if attributeType.MatchString(s) {
		return s
	}
	if s == "" {
		return "unknown"
	}
	return "type_" + hex.EncodeToString([]byte(s))
}
