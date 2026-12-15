package components

import (
	"strings"
	"testing"

	"github.com/jorgerojas26/lazysql/internal/erd"
)

func TestERDViewContentSupportsDatabaseAndConnectedTableScopes(t *testing.T) {
	schema := erd.Schema{Database: "sales", Tables: []erd.Table{
		{Schema: "public", Name: "customers", Columns: []erd.Column{{Name: "id", Type: "integer"}}, PrimaryKey: []string{"id"}},
		{Schema: "public", Name: "orders", Columns: []erd.Column{{Name: "id", Type: "integer"}, {Name: "customer_id", Type: "integer"}}, PrimaryKey: []string{"id"}},
		{Schema: "public", Name: "unrelated", Columns: []erd.Column{{Name: "id", Type: "integer"}}, PrimaryKey: []string{"id"}},
	}, ForeignKeys: []erd.ForeignKey{{Name: "fk_orders_customers", FromSchema: "public", FromTable: "orders", ToSchema: "public", ToTable: "customers", Pairs: []erd.ColumnPair{{From: "customer_id", To: "id"}}}}}
	allTitle, all, err := erdViewContent(schema, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(allTitle, "sales") || len(all.Tables) != 3 {
		t.Fatalf("database scope omitted tables: %#v", all.Tables)
	}
	tableTitle, connected, err := erdViewContent(schema, "public", "customers")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tableTitle, "customers") || len(connected.Tables) != 2 {
		t.Fatalf("wrong connected-table scope: %#v", connected.Tables)
	}
}

func TestERDViewContentReportsUnknownSelectedTable(t *testing.T) {
	_, _, err := erdViewContent(erd.Schema{Database: "sales", Tables: []erd.Table{{Name: "present"}}}, "", "missing")
	if err == nil {
		t.Fatal("expected unknown table error")
	}
}

func TestERDDisplayOmitsRedundantDatabaseAndPublicSchema(t *testing.T) {
	for _, tc := range []struct {
		schema string
		want   string
	}{
		{schema: "", want: "orders"},
		{schema: "sales", want: "orders"},
		{schema: "public", want: "orders"},
		{schema: "accounting", want: "accounting.orders"},
	} {
		if got := displayERDTableName("sales", tc.schema, "orders"); got != tc.want {
			t.Errorf("displayERDTableName(%q): got %q, want %q", tc.schema, got, tc.want)
		}
	}

	title, _, err := erdViewContent(erd.Schema{Database: "sales", Tables: []erd.Table{{Schema: "public", Name: "orders"}}}, "public", "orders")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(title, "sales") != 1 {
		t.Fatalf("database name should appear only in the view title: %q", title)
	}
}

func TestERDDetailsDoNotRepeatDatabaseName(t *testing.T) {
	user := erd.Table{Schema: "public", Name: "User", Columns: []erd.Column{{Name: "id", Type: "varchar"}, {Name: "password", Type: "varchar"}}, PrimaryKey: []string{"id"}}
	assignment := erd.Table{Schema: "public", Name: "assignment", Columns: []erd.Column{{Name: "userId", Type: "varchar"}}}
	schema := erd.Schema{
		Database: "sistema_contable",
		Tables:   []erd.Table{user, assignment},
		ForeignKeys: []erd.ForeignKey{{
			Name: "fk_assignment_user", FromSchema: "public", FromTable: "assignment", ToSchema: "public", ToTable: "User",
			Pairs: []erd.ColumnPair{{From: "userId", To: "id"}},
		}},
	}

	columns := formatERDEntity(schema, user)
	relations := formatERDRelations(schema, assignment)
	for label, content := range map[string]string{"columns": columns, "relations": relations} {
		if strings.Contains(content, schema.Database) {
			t.Errorf("%s repeats the database name: %s", label, content)
		}
	}
	if !strings.Contains(relations, "REFERENCES User") || !strings.Contains(relations, "userId  →  id") {
		t.Fatalf("relationship details missing concise table or column names: %s", relations)
	}
}
