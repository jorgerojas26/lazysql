package erd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sampleMermaidGraph() Graph {
	parent := Table{
		Schema: "sales data", Name: `Order"Header`,
		Columns:    []Column{{Name: "tenant id", Type: "varchar(32)", Nullable: false, NullabilityKnown: true}, {Name: "order id", Type: "bigint", Nullable: false, NullabilityKnown: true}, {Name: "display name", Type: "text", Nullable: true, NullabilityKnown: true}},
		PrimaryKey: []string{"tenant id", "order id"},
		KeysKnown:  true,
	}
	child := Table{
		Schema: "sales data", Name: "line-items",
		Columns:           []Column{{Name: "tenant_id", Type: "varchar(32)", NullabilityKnown: true}, {Name: "order_ref", Type: "bigint", NullabilityKnown: true}, {Name: "sku", Type: "varchar(64)", NullabilityKnown: true}},
		UniqueConstraints: []UniqueConstraint{{Name: "uq_line_order_sku", Columns: []string{"tenant_id", "order_ref", "sku"}}},
		KeysKnown:         true,
	}
	return Graph{
		Database: "sales",
		Root:     TableRef{Schema: parent.Schema, Name: parent.Name},
		Entities: []GraphEntity{{Table: parent}, {Table: child, Depth: 1, Side: 1}},
		Relationships: []ForeignKey{{
			Name: "fk_line_order", FromSchema: child.Schema, FromTable: child.Name,
			ToSchema: parent.Schema, ToTable: parent.Name,
			Pairs: []ColumnPair{{From: "tenant_id", To: "tenant id"}, {From: "order_ref", To: "order id"}},
		}},
	}
}

func TestRenderMermaidDeterministicSafeAliasesAndCompositeForeignKeys(t *testing.T) {
	graph := sampleMermaidGraph()
	first, err := RenderMermaid(graph)
	if err != nil {
		t.Fatal(err)
	}
	second, err := RenderMermaid(graph)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("same graph did not produce deterministic Mermaid output")
	}
	for _, want := range []string{
		"erDiagram\n",
		`["sales data.Order\"Header"] {`,
		`varchar(32) "tenant id" PK`,
		`varchar(32) "tenant_id" FK, UK`,
		` : "fk_line_order (tenant_id -> tenant id, order_ref -> order id)"`,
		`o{--||`,
	} {
		if !strings.Contains(first, want) {
			t.Errorf("Mermaid output missing %q:\n%s", want, first)
		}
	}
	if strings.Contains(first, "password") || strings.Contains(first, "SELECT") {
		t.Fatalf("export included non-schema information: %s", first)
	}
}

func TestRenderMermaidDoesNotInventUnknownCardinality(t *testing.T) {
	parent := Table{Schema: "public", Name: "parent", Columns: []Column{{Name: "id", NullabilityKnown: true}}, KeysKnown: true}
	child := Table{Schema: "public", Name: "child", Columns: []Column{{Name: "parent_id"}}, KeysKnown: false}
	graph := Graph{
		Root:          TableRef{Schema: "public", Name: "parent"},
		Entities:      []GraphEntity{{Table: parent}, {Table: child, Depth: 1, Side: 1}},
		Relationships: []ForeignKey{{Name: "fk_unknown", FromSchema: "public", FromTable: "child", ToSchema: "public", ToTable: "parent", Pairs: []ColumnPair{{From: "parent_id", To: "id"}}}},
	}
	output, err := RenderMermaid(graph)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "%% Relationship \"fk_unknown (parent_id -> id)\" omitted: cardinality metadata is unknown") {
		t.Fatalf("unknown relationship cardinality was not disclosed: %s", output)
	}
	if strings.Contains(output, "--") {
		t.Fatalf("unknown cardinality was emitted as an invented Mermaid relation: %s", output)
	}
}

func TestRenderMermaidHandlesRepeatedTableNamesAcrossSchemas(t *testing.T) {
	graph := Graph{
		Database: "catalog",
		Root:     TableRef{Schema: "one", Name: "users"},
		Entities: []GraphEntity{
			{Table: Table{Schema: "one", Name: "users", Columns: []Column{{Name: "id", Type: "integer"}}}},
			{Table: Table{Schema: "two", Name: "users", Columns: []Column{{Name: "id", Type: "integer"}}}, Depth: 1, Side: 1},
		},
	}
	output, err := RenderMermaid(graph)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(output, `"one.users"`) != 1 || strings.Count(output, `"two.users"`) != 1 {
		t.Fatalf("schema-qualified aliases missing or ambiguous: %s", output)
	}
	if strings.Count(output, "[\"") != 2 {
		t.Fatalf("expected two safe deterministic entity IDs: %s", output)
	}
}

func TestRenderMermaidDoesNotInventRelationships(t *testing.T) {
	graph := Graph{
		Root:     TableRef{Schema: "public", Name: "events"},
		Entities: []GraphEntity{{Table: Table{Schema: "public", Name: "events", Columns: []Column{{Name: "user_id", Type: "integer"}}}}},
	}
	output, err := RenderMermaid(graph)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output, "--") || !strings.Contains(output, `"user_id"`) {
		t.Fatalf("unexpected relation or missing attribute: %s", output)
	}
}

func TestWriteMermaidFileSafeNoOverwriteAndExplicitReplace(t *testing.T) {
	graph := sampleMermaidGraph()
	destination := filepath.Join(t.TempDir(), "schema.mmd")
	if err := WriteMermaidFile(context.Background(), destination, graph, false); err != nil {
		t.Fatal(err)
	}
	initial, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteMermaidFile(context.Background(), destination, graph, false); err == nil {
		t.Fatal("expected existing file to be protected")
	}
	unchanged, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if string(initial) != string(unchanged) {
		t.Fatal("no-overwrite attempt changed the existing file")
	}
	if err := WriteMermaidFile(context.Background(), destination, graph, true); err != nil {
		t.Fatal(err)
	}
	updated, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(updated), "erDiagram\n") {
		t.Fatalf("replacement did not contain Mermaid output: %s", updated)
	}
}

func TestWriteMermaidFileHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	destination := filepath.Join(t.TempDir(), "cancelled.mmd")
	if err := WriteMermaidFile(ctx, destination, sampleMermaidGraph(), false); err == nil {
		t.Fatal("expected canceled export to fail")
	}
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatalf("canceled export created destination: %v", err)
	}
}
