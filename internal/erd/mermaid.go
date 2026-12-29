package erd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RenderMermaid serializes the graph's current entities and declared
// relationships as a Mermaid erDiagram. It includes every column even when
// the terminal canvas has folded columns for display.
func RenderMermaid(graph Graph) (string, error) {
	schema := Schema{Database: graph.Database}
	for _, entity := range graph.Entities {
		schema.Tables = append(schema.Tables, entity.Table)
	}
	schema.ForeignKeys = append(schema.ForeignKeys, graph.Relationships...)
	if len(schema.Tables) == 0 {
		return "", errors.New("cannot render an empty ERD graph")
	}
	if err := (Schema{Database: schema.Database, Tables: schema.Tables}).Validate(); err != nil {
		return "", err
	}
	if _, found := findGraphEntity(graph.Entities, graph.Root); !found {
		return "", errors.New("ERD graph root is missing")
	}

	tables := append([]Table(nil), schema.Tables...)
	sort.Slice(tables, func(i, j int) bool {
		return refKey(TableRef{Schema: tables[i].Schema, Name: tables[i].Name}) < refKey(TableRef{Schema: tables[j].Schema, Name: tables[j].Name})
	})
	ids := make(map[string]string, len(tables))
	usedIDs := make(map[string]string, len(tables))
	for _, table := range tables {
		key := refKey(TableRef{Schema: table.Schema, Name: table.Name})
		digest := sha256.Sum256([]byte(key))
		id := "T_" + hex.EncodeToString(digest[:8])
		if previous, collision := usedIDs[id]; collision && previous != key {
			id = "T_" + hex.EncodeToString(digest[:])
		}
		ids[key] = id
		usedIDs[id] = key
	}

	fkColumns := make(map[string]map[string]bool)
	for _, fk := range schema.ForeignKeys {
		key := refKey(TableRef{Schema: fk.FromSchema, Name: fk.FromTable})
		if fkColumns[key] == nil {
			fkColumns[key] = make(map[string]bool)
		}
		for _, pair := range fk.Pairs {
			fkColumns[key][pair.From] = true
		}
	}

	var out strings.Builder
	out.WriteString("erDiagram\n")
	for _, table := range tables {
		key := refKey(TableRef{Schema: table.Schema, Name: table.Name})
		fmt.Fprintf(&out, "  %s[%s] {\n", ids[key], mermaidQuoted(mermaidTableDisplayName(table)))
		for _, column := range table.Columns {
			markers := make([]string, 0, 3)
			if contains(table.PrimaryKey, column.Name) {
				markers = append(markers, "PK")
			}
			if fkColumns[key][column.Name] {
				markers = append(markers, "FK")
			}
			for _, unique := range table.UniqueConstraints {
				if contains(unique.Columns, column.Name) {
					markers = append(markers, "UK")
					break
				}
			}
			typeName := mermaidType(column.Type)
			attributeName := mermaidQuoted(column.Name)
			if len(markers) > 0 {
				fmt.Fprintf(&out, "    %s %s %s", typeName, attributeName, strings.Join(markers, ", "))
			} else {
				fmt.Fprintf(&out, "    %s %s", typeName, attributeName)
			}
			comment := []string{}
			if strings.TrimSpace(column.Type) != typeName {
				comment = append(comment, "type: "+column.Type)
			}
			if column.Nullable {
				comment = append(comment, "NULL")
			} else {
				comment = append(comment, "NOT NULL")
			}
			if len(comment) > 0 {
				fmt.Fprintf(&out, " %s", mermaidComment(strings.Join(comment, "; ")))
			}
			out.WriteByte('\n')
		}
		out.WriteString("  }\n")
	}

	keys := append([]ForeignKey(nil), schema.ForeignKeys...)
	sort.Slice(keys, func(i, j int) bool { return foreignKeyKey(keys[i]) < foreignKeyKey(keys[j]) })
	for index, fk := range keys {
		cardinality, err := Cardinality(schema, fk)
		if err != nil {
			return "", err
		}
		from := ids[refKey(TableRef{Schema: fk.FromSchema, Name: fk.FromTable})]
		to := ids[refKey(TableRef{Schema: fk.ToSchema, Name: fk.ToTable})]
		label := fk.Name
		if label == "" {
			label = fmt.Sprintf("foreign_key_%d", index+1)
		}
		if len(fk.Pairs) > 0 {
			pairs := make([]string, len(fk.Pairs))
			for i, pair := range fk.Pairs {
				pairs[i] = pair.From + " -> " + pair.To
			}
			label += " (" + strings.Join(pairs, ", ") + ")"
		}
		left, leftKnown := mermaidCardinality(cardinality.TargetToSource)
		right, rightKnown := mermaidCardinality(cardinality.SourceToTarget)
		if from == "" || to == "" || !leftKnown || !rightKnown {
			out.WriteString("  %% Relationship " + mermaidQuoted(label) + " omitted: cardinality metadata is unknown\n")
			continue
		}
		fmt.Fprintf(&out, "  %s %s--%s %s : %s\n", from, left, right, to, mermaidQuoted(label))
	}
	return out.String(), nil
}

// WriteMermaidFile writes a Mermaid graph atomically. When overwrite is false,
// the destination is created with an atomic no-replace link operation.
func WriteMermaidFile(ctx context.Context, destination string, graph Graph, overwrite bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(destination) == "" {
		return errors.New("mermaid destination path is required")
	}
	content, err := RenderMermaid(graph)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	directory := filepath.Dir(destination)
	temporary, err := os.CreateTemp(directory, ".lazysql-erd-*.mmd")
	if err != nil {
		return fmt.Errorf("create temporary Mermaid file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)

	if _, err := temporary.WriteString(content); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write Mermaid file: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("sync Mermaid file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close Mermaid file: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if overwrite {
		if err := os.Rename(temporaryPath, destination); err != nil {
			return fmt.Errorf("replace Mermaid destination: %w", err)
		}
		return nil
	}
	if err := os.Link(temporaryPath, destination); err != nil {
		return fmt.Errorf("create Mermaid destination without overwriting: %w", err)
	}
	return nil
}

func findGraphEntity(entities []GraphEntity, ref TableRef) (GraphEntity, bool) {
	key := refKey(ref)
	for _, entity := range entities {
		if refKey(TableRef{Schema: entity.Table.Schema, Name: entity.Table.Name}) == key {
			return entity, true
		}
	}
	return GraphEntity{}, false
}

func mermaidTableDisplayName(table Table) string {
	if table.Schema == "" {
		return table.Name
	}
	return table.Schema + "." + table.Name
}

func mermaidCardinality(value Multiplicity) (string, bool) {
	switch value {
	case MultiplicityExactlyOne:
		return "||", true
	case MultiplicityZeroOrOne:
		return "o|", true
	case MultiplicityZeroOrMany:
		return "o{", true
	case MultiplicityOneOrMany:
		return "|{", true
	default:
		return "", false
	}
}

func mermaidType(value string) string {
	value = strings.TrimSpace(value)
	var out strings.Builder
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-()[]", r) {
			out.WriteRune(r)
		} else if out.Len() > 0 && !strings.HasSuffix(out.String(), "_") {
			out.WriteByte('_')
		}
	}
	result := strings.Trim(out.String(), "_")
	if result == "" || result[0] < 'A' || result[0] > 'z' || result[0] >= '[' && result[0] <= '`' {
		result = "type_" + result
	}
	return result
}

func mermaidQuoted(value string) string {
	var out strings.Builder
	for _, r := range value {
		switch r {
		case '\\':
			out.WriteString("\\\\")
		case '"':
			out.WriteString("\\\"")
		case '\n', '\r':
			out.WriteByte(' ')
		default:
			if r < 0x20 {
				out.WriteByte(' ')
			} else {
				out.WriteRune(r)
			}
		}
	}
	return `"` + out.String() + `"`
}

func mermaidComment(value string) string {
	value = strings.ReplaceAll(value, `"`, `'`)
	value = strings.ReplaceAll(value, "\n", " ")
	value = strings.ReplaceAll(value, "\r", " ")
	return `"` + value + `"`
}
