package erd

import "testing"

func TestBuildGraphUsesDeclaredDirectRelationshipsAndPreservesCompositeKeys(t *testing.T) {
	schema := Schema{
		Database: "shop",
		Tables: []Table{
			{Schema: "crm", Name: "users", Columns: []Column{{Name: "id"}, {Name: "tenant_id"}}, PrimaryKey: []string{"tenant_id", "id"}},
			{Schema: "sales", Name: "orders", Columns: []Column{{Name: "id"}, {Name: "tenant_id"}, {Name: "user_id"}}, PrimaryKey: []string{"id"}},
			{Schema: "sales", Name: "order_events", Columns: []Column{{Name: "id"}, {Name: "order_id"}}, PrimaryKey: []string{"id"}},
			{Schema: "sales", Name: "employees", Columns: []Column{{Name: "id"}, {Name: "manager_id"}}, PrimaryKey: []string{"id"}},
			{Schema: "audit", Name: "users", Columns: []Column{{Name: "id"}}, PrimaryKey: []string{"id"}},
		},
		ForeignKeys: []ForeignKey{
			{Name: "fk_order_user", FromSchema: "sales", FromTable: "orders", ToSchema: "crm", ToTable: "users", Pairs: []ColumnPair{{From: "tenant_id", To: "tenant_id"}, {From: "user_id", To: "id"}}},
			{Name: "fk_order_creator", FromSchema: "sales", FromTable: "orders", ToSchema: "crm", ToTable: "users", Pairs: []ColumnPair{{From: "tenant_id", To: "tenant_id"}, {From: "user_id", To: "id"}}},
			{Name: "fk_event_order", FromSchema: "sales", FromTable: "order_events", ToSchema: "sales", ToTable: "orders", Pairs: []ColumnPair{{From: "order_id", To: "id"}}},
			{Name: "fk_manager", FromSchema: "sales", FromTable: "employees", ToSchema: "sales", ToTable: "employees", Pairs: []ColumnPair{{From: "manager_id", To: "id"}}},
		},
	}

	graph, err := BuildGraph(schema, TableRef{Schema: "sales", Name: "orders"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(graph.Entities) != 3 {
		t.Fatalf("depth-one graph has %d entities, want selected table and two directly related tables", len(graph.Entities))
	}
	if len(graph.Relationships) != 3 {
		t.Fatalf("depth-one graph has %d relationships, want two FKs to users and one incoming FK", len(graph.Relationships))
	}
	if graph.Relationships[0].Name == graph.Relationships[1].Name {
		t.Fatal("multiple relationships between the same tables were collapsed")
	}
	for _, relationship := range graph.Relationships {
		if relationship.Name == "fk_order_user" || relationship.Name == "fk_order_creator" {
			if len(relationship.Pairs) != 2 || relationship.Pairs[0].From != "tenant_id" || relationship.Pairs[1].From != "user_id" {
				t.Fatalf("composite FK order was not preserved: %+v", relationship.Pairs)
			}
		}
	}

	selfGraph, err := BuildGraph(schema, TableRef{Schema: "sales", Name: "employees"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(selfGraph.Entities) != 1 || len(selfGraph.Relationships) != 1 {
		t.Fatalf("self-reference graph = %+v", selfGraph)
	}
}

func TestBuildGraphExpandsByDepthAndDistinguishesSchemas(t *testing.T) {
	schema := Schema{
		Database: "shop",
		Tables: []Table{
			{Schema: "crm", Name: "users", Columns: []Column{{Name: "id"}}},
			{Schema: "audit", Name: "users", Columns: []Column{{Name: "id"}}},
			{Schema: "sales", Name: "orders", Columns: []Column{{Name: "id"}, {Name: "user_id"}}},
			{Schema: "sales", Name: "events", Columns: []Column{{Name: "id"}, {Name: "order_id"}}},
		},
		ForeignKeys: []ForeignKey{
			{Name: "fk_order_user", FromSchema: "sales", FromTable: "orders", ToSchema: "crm", ToTable: "users", Pairs: []ColumnPair{{From: "user_id", To: "id"}}},
			{Name: "fk_event_order", FromSchema: "sales", FromTable: "events", ToSchema: "sales", ToTable: "orders", Pairs: []ColumnPair{{From: "order_id", To: "id"}}},
		},
	}
	graph, err := BuildGraph(schema, TableRef{Schema: "sales", Name: "orders"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(graph.Entities) != 3 || len(graph.Relationships) != 2 {
		t.Fatalf("unexpected expanded graph: %+v", graph)
	}
}

func TestCardinalityUsesUniqueConstraintAndNullability(t *testing.T) {
	schema := Schema{
		Tables: []Table{
			{Schema: "public", Name: "parent", Columns: []Column{{Name: "id"}}, PrimaryKey: []string{"id"}},
			{Schema: "public", Name: "child", Columns: []Column{{Name: "parent_id", Nullable: true}}, UniqueConstraints: []UniqueConstraint{{Name: "uq_child_parent", Columns: []string{"parent_id"}}}},
		},
		ForeignKeys: []ForeignKey{{Name: "fk_child_parent", FromSchema: "public", FromTable: "child", ToSchema: "public", ToTable: "parent", Pairs: []ColumnPair{{From: "parent_id", To: "id"}}}},
	}
	cardinality, err := Cardinality(schema, schema.ForeignKeys[0])
	if err != nil {
		t.Fatal(err)
	}
	if cardinality.SourceToTarget != "0..1" || cardinality.TargetToSource != "0..1" {
		t.Fatalf("unexpected one-to-one cardinality: %+v", cardinality)
	}

	schema.Tables[1].UniqueConstraints = nil
	cardinality, err = Cardinality(schema, schema.ForeignKeys[0])
	if err != nil {
		t.Fatal(err)
	}
	if cardinality.TargetToSource != "0..*" {
		t.Fatalf("without uniqueness, inverse cardinality must remain many: %+v", cardinality)
	}
}

func TestMergeSchemasDeduplicatesIncrementalMetadata(t *testing.T) {
	base := Schema{Database: "shop", Tables: []Table{{Schema: "public", Name: "users", Columns: []Column{{Name: "id"}}}}}
	additional := Schema{Database: "shop", Tables: []Table{{Schema: "public", Name: "users", Columns: []Column{{Name: "id"}, {Name: "email"}}}, {Schema: "public", Name: "orders", Columns: []Column{{Name: "id"}}}}}
	merged, err := MergeSchemas(base, additional)
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.Tables) != 2 || len(merged.Tables[1].Columns) != 2 {
		t.Fatalf("incremental merge did not replace/merge table metadata: %+v", merged.Tables)
	}
}
