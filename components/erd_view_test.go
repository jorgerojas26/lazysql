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
	if !strings.Contains(allTitle, "sales") || !strings.Contains(all, `"unrelated"`) {
		t.Fatalf("database scope omitted tables: %s", all)
	}
	tableTitle, connected, err := erdViewContent(schema, "public", "customers")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tableTitle, "connected tables") || !strings.Contains(connected, `"orders"`) || strings.Contains(connected, `"unrelated"`) {
		t.Fatalf("wrong connected-table scope: %s", connected)
	}
}

func TestERDViewContentReportsUnknownSelectedTable(t *testing.T) {
	_, _, err := erdViewContent(erd.Schema{Database: "sales", Tables: []erd.Table{{Name: "present"}}}, "", "missing")
	if err == nil {
		t.Fatal("expected unknown table error")
	}
}
