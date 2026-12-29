package erd

import (
	"reflect"
	"strings"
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

func TestLayoutCompactColumnsOmitTypesAndNullability(t *testing.T) {
	table := Table{Schema: "public", Name: "users", Columns: []Column{{Name: "id", Type: "integer", Nullable: false}}, PrimaryKey: []string{"id"}}
	compact := LayoutOptions{ShowColumns: true, ShowKeyMarkers: true}
	line := columnDisplay(table.Columns[0], table, compact)
	if strings.Contains(line, "integer") || strings.Contains(line, "NOT NULL") {
		t.Fatalf("compact column line includes verbose metadata: %q", line)
	}
	if !strings.Contains(line, "PK") || !strings.Contains(line, "id") {
		t.Fatalf("compact column line lost its key marker or name: %q", line)
	}
	withTypes := compact
	withTypes.ShowDataTypes = true
	if line := columnDisplay(table.Columns[0], table, withTypes); !strings.Contains(line, "integer") {
		t.Fatalf("type-enabled column line = %q", line)
	}
	withNullability := compact
	withNullability.ShowNullability = true
	if line := columnDisplay(table.Columns[0], table, withNullability); !strings.Contains(line, "NOT NULL") {
		t.Fatalf("nullability-enabled column line = %q", line)
	}
	compactLayout := LayoutGraph(Graph{Root: TableRef{Schema: table.Schema, Name: table.Name}, Entities: []GraphEntity{{Table: table}}}, compact)
	verboseLayout := LayoutGraph(Graph{Root: TableRef{Schema: table.Schema, Name: table.Name}, Entities: []GraphEntity{{Table: table}}}, LayoutOptions{ShowColumns: true, ShowDataTypes: true, ShowNullability: true, ShowKeyMarkers: true})
	if compactLayout.Entities[0].Width >= verboseLayout.Entities[0].Width {
		t.Fatalf("compact width %d is not smaller than verbose width %d", compactLayout.Entities[0].Width, verboseLayout.Entities[0].Width)
	}
}

func TestLayoutOrdersRelatedLayersToReduceCrossings(t *testing.T) {
	root := Table{Schema: "public", Name: "root"}
	parents := []Table{{Schema: "public", Name: "a_parent"}, {Schema: "public", Name: "z_parent"}}
	children := []Table{{Schema: "public", Name: "a_child"}, {Schema: "public", Name: "z_child"}}
	graph := Graph{
		Root: TableRef{Schema: root.Schema, Name: root.Name},
		Entities: []GraphEntity{
			{Table: root},
			{Table: parents[0], Depth: 1, Side: 1},
			{Table: parents[1], Depth: 1, Side: 1},
			{Table: children[0], Depth: 2, Side: 1},
			{Table: children[1], Depth: 2, Side: 1},
		},
		Relationships: []ForeignKey{
			{Name: "root_a", FromSchema: "public", FromTable: parents[0].Name, ToSchema: "public", ToTable: root.Name, Pairs: []ColumnPair{{From: "root_id", To: "id"}}},
			{Name: "root_z", FromSchema: "public", FromTable: parents[1].Name, ToSchema: "public", ToTable: root.Name, Pairs: []ColumnPair{{From: "root_id", To: "id"}}},
			{Name: "a_to_z", FromSchema: "public", FromTable: children[1].Name, ToSchema: "public", ToTable: parents[0].Name, Pairs: []ColumnPair{{From: "parent_id", To: "id"}}},
			{Name: "z_to_a", FromSchema: "public", FromTable: children[0].Name, ToSchema: "public", ToTable: parents[1].Name, Pairs: []ColumnPair{{From: "parent_id", To: "id"}}},
		},
	}
	layout := LayoutGraph(graph, LayoutOptions{ShowColumns: true})
	positions := map[string]EntityPosition{}
	for _, position := range layout.Entities {
		positions[position.Table.Name] = position
	}
	if positions["z_child"].Y >= positions["a_child"].Y {
		t.Fatalf("depth-two entities were not ordered by their parents: z_child=%+v a_child=%+v", positions["z_child"], positions["a_child"])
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

func TestCenterLayerUsesConfiguredGap(t *testing.T) {
	positions := []EntityPosition{{Height: 2}, {Height: 2}}
	centerLayer(positions, []int{0, 1}, 20, 5)
	if positions[0].Y != 5 || positions[1].Y != 12 {
		t.Fatalf("centered layer positions = %+v, want Y=5 and Y=12", positions)
	}
}
