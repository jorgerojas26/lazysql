package erd

import "testing"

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
