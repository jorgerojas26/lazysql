package erd

import (
	"reflect"
	"testing"

	"github.com/mattn/go-runewidth"
)

func TestLayoutGraphIsDeterministicAndDoesNotOverlap(t *testing.T) {
	schema := Schema{Database: "shop"}
	root := Table{Schema: "sales", Name: "orders", Columns: []Column{{Name: "id", Type: "integer"}, {Name: "customer_id", Type: "integer"}}, PrimaryKey: []string{"id"}}
	schema.Tables = append(schema.Tables, root)
	for i := 0; i < 24; i++ {
		name := string(rune('a' + i))
		table := Table{Schema: "sales", Name: "items_" + name, Columns: []Column{{Name: "id"}, {Name: "order_id"}, {Name: "description", Type: "varchar"}}}
		schema.Tables = append(schema.Tables, table)
		schema.ForeignKeys = append(schema.ForeignKeys, ForeignKey{
			Name: "fk_" + table.Name, FromSchema: table.Schema, FromTable: table.Name,
			ToSchema: root.Schema, ToTable: root.Name,
			Pairs: []ColumnPair{{From: "order_id", To: "id"}},
		})
	}
	graph, err := BuildGraph(schema, TableRef{Schema: root.Schema, Name: root.Name}, 1)
	if err != nil {
		t.Fatal(err)
	}
	options := LayoutOptions{ShowColumns: true, MaxEntityWidth: 36}
	layout := LayoutGraph(graph, options)
	if layout.Width <= 0 || layout.Height <= 0 || len(layout.Entities) != len(schema.Tables) {
		t.Fatalf("invalid layout bounds/entities: %+v", layout)
	}
	var rootPosition *EntityPosition
	for i := range layout.Entities {
		position := &layout.Entities[i]
		if position.Table.Name == root.Name {
			rootPosition = position
		}
		for j := i + 1; j < len(layout.Entities); j++ {
			other := layout.Entities[j]
			overlapX := position.X < other.X+other.Width && other.X < position.X+position.Width
			overlapY := position.Y < other.Y+other.Height && other.Y < position.Y+position.Height
			if overlapX && overlapY {
				t.Fatalf("entity boxes overlap: %+v and %+v", *position, other)
			}
		}
	}
	if rootPosition == nil || rootPosition.X == 0 {
		t.Fatalf("root should be placed between incoming entities and the right margin: %+v", rootPosition)
	}
	if again := LayoutGraph(graph, options); !reflect.DeepEqual(layout, again) {
		t.Fatal("identical graph inputs produced different layouts")
	}
}

func TestLayoutGraphUsesTerminalCellWidthsForUnicodeNames(t *testing.T) {
	table := Table{Schema: "public", Name: "顧客", Columns: []Column{{Name: "氏名", Type: "文字列"}}}
	graph := Graph{Root: TableRef{Schema: table.Schema, Name: table.Name}, Entities: []GraphEntity{{Table: table}}}
	layout := LayoutGraph(graph, LayoutOptions{ShowColumns: true, MaxEntityWidth: 48})
	want := runewidth.StringWidth("顧客") + 4
	if layout.Entities[0].Width < want {
		t.Fatalf("box width %d is smaller than the terminal-cell title width %d", layout.Entities[0].Width, want)
	}
}

func TestLayoutGraphFoldsColumnsWithoutRemovingEntities(t *testing.T) {
	table := Table{Schema: "public", Name: "events", Columns: []Column{{Name: "id"}, {Name: "description"}}}
	graph := Graph{Root: TableRef{Schema: table.Schema, Name: table.Name}, Entities: []GraphEntity{{Table: table}}}
	folded := LayoutGraph(graph, LayoutOptions{})
	expanded := LayoutGraph(graph, LayoutOptions{ShowColumns: true})
	if len(folded.Entities) != 1 || folded.Entities[0].Height >= expanded.Entities[0].Height {
		t.Fatalf("column folding did not change box height: folded=%+v expanded=%+v", folded, expanded)
	}
}
