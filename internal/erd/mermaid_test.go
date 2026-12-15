package erd

import (
	"strings"
	"testing"
)

func TestMermaidDeterministicCompositeAndSchemas(t *testing.T) {
	s := Schema{Tables: []Table{
		{Schema: "b", Name: "order item", Columns: []Column{{Name: "tenant id", Type: "int"}, {Name: "user-id", Type: "int", Nullable: true}}, PrimaryKey: []string{"tenant id", "user-id"}},
		{Schema: "a", Name: "order item", Columns: []Column{{Name: "tenant id", Type: "int"}, {Name: "user-id", Type: "int"}}, PrimaryKey: []string{"tenant id", "user-id"}},
	}, ForeignKeys: []ForeignKey{{Name: "fk order", FromSchema: "b", FromTable: "order item", ToSchema: "a", ToTable: "order item", Pairs: []ColumnPair{{From: "tenant id", To: "tenant id"}, {From: "user-id", To: "user-id"}}}}}
	got, err := Mermaid(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `T1["a.order item"]`) || !strings.Contains(got, `T2["b.order item"]`) {
		t.Fatalf("missing distinct aliases: %s", got)
	}
	if strings.Count(got, "|o..o{") != 1 {
		t.Fatalf("composite FK must form one relationship: %s", got)
	}
	if !strings.Contains(got, "T1 |o..o{ T2") {
		t.Fatalf("nullable FK cardinality missing: %s", got)
	}
	other, err := Mermaid(s)
	if err != nil || got != other {
		t.Fatalf("nondeterministic render: %v", err)
	}
}

func TestMermaidRejectsIncompleteFK(t *testing.T) {
	s := Schema{Tables: []Table{{Name: "a", Columns: []Column{{Name: "id", Type: "int"}}}}, ForeignKeys: []ForeignKey{{Name: "bad", FromTable: "a", ToTable: "missing", Pairs: []ColumnPair{{From: "id", To: "id"}}}}}
	if _, err := Mermaid(s); err == nil {
		t.Fatal("expected error")
	}
}

func TestMermaidEmptyAndSpecialTables(t *testing.T) {
	s := Schema{Tables: []Table{{Name: "empty"}, {Name: "has\"quote", Columns: []Column{{Name: "column name", Type: "varchar(255)"}}}}}
	got, err := Mermaid(s)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "T1[\"empty\"] {") {
		t.Fatalf("empty entity has attribute block: %s", got)
	}
	if !strings.Contains(got, "x_636f6c756d6e206e616d65") {
		t.Fatalf("special attribute lost: %s", got)
	}
	if !strings.Contains(got, "x_6861732271756f7465") {
		t.Fatalf("special table name was not reversibly encoded: %s", got)
	}
}
