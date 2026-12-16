package erd

import (
	"strings"
	"testing"
)

func sampleSchema() Schema {
	return Schema{Database: "sales", Tables: []Table{
		{Schema: "public", Name: "customers", Columns: []Column{{Name: "id", Type: "integer", NullabilityKnown: true}, {Name: "tenant_id", Type: "integer", NullabilityKnown: true}, {Name: "name", Type: "text", Nullable: true, NullabilityKnown: true}}, PrimaryKey: []string{"tenant_id", "id"}, KeysKnown: true},
		{Schema: "public", Name: "orders", Columns: []Column{{Name: "id", Type: "integer", NullabilityKnown: true}, {Name: "tenant_id", Type: "integer", NullabilityKnown: true}, {Name: "customer_id", Type: "integer", Nullable: true, NullabilityKnown: true}}, PrimaryKey: []string{"id"}, KeysKnown: true},
		{Schema: "audit", Name: "orders", Columns: []Column{{Name: "id", Type: "integer", NullabilityKnown: true}}, PrimaryKey: []string{"id"}, KeysKnown: true},
	}, ForeignKeys: []ForeignKey{{Name: "fk_orders_customer", FromSchema: "public", FromTable: "orders", ToSchema: "public", ToTable: "customers", Pairs: []ColumnPair{{From: "tenant_id", To: "tenant_id"}, {From: "customer_id", To: "id"}}}}}
}

func TestConnectedSchemaIncludesDirectReferencesAndKeepsSameNameSchemasDistinct(t *testing.T) {
	got, err := ConnectedSchema(sampleSchema(), "public", "customers")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tables) != 2 || len(got.ForeignKeys) != 1 {
		t.Fatalf("scope tables=%d keys=%d", len(got.Tables), len(got.ForeignKeys))
	}
	if got.Tables[0].Schema != "public" || got.Tables[1].Name != "orders" {
		t.Fatalf("unexpected related tables: %+v", got.Tables)
	}
	if _, err := ConnectedSchema(sampleSchema(), "public", "missing"); err == nil {
		t.Fatal("expected missing selected table error")
	}
}

func TestRenderShowsKeysPairsAndCardinalityDeterministically(t *testing.T) {
	schema := sampleSchema()
	first, err := Render(schema)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Render(schema)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("render is not deterministic")
	}
	for _, want := range []string{"DATABASE  \"sales\"", "\"public\".\"customers\"", "PK", "FK", "0..1 ──< 0..*", "\"public\".\"orders\".\"tenant_id\"  →  \"public\".\"customers\".\"tenant_id\"", "\"public\".\"orders\".\"customer_id\"  →  \"public\".\"customers\".\"id\""} {
		if !strings.Contains(first, want) {
			t.Errorf("render missing %q:\n%s", want, first)
		}
	}
}

func TestRenderTablesWithoutForeignKeys(t *testing.T) {
	schema := Schema{Database: "isolated", Tables: []Table{{Name: "standalone", Columns: []Column{{Name: "a b", Type: "varchar(20)"}}}}}
	got, err := Render(schema)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "No declared foreign keys in this scope") || !strings.Contains(got, `"a b"`) {
		t.Fatalf("unexpected ERD view: %s", got)
	}
}
