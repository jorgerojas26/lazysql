package components

import (
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/commands"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

func TestERDCanvasDrawsConnectedEntityBoxesAndSupportsNavigation(t *testing.T) {
	parent := erd.Table{Schema: "public", Name: "parent", Columns: []erd.Column{{Name: "id", Type: "integer"}}, PrimaryKey: []string{"id"}}
	child := erd.Table{Schema: "public", Name: "child", Columns: []erd.Column{{Name: "parent_id", Type: "integer"}}}
	schema := erd.Schema{Database: "shop", Tables: []erd.Table{parent, child}, ForeignKeys: []erd.ForeignKey{{
		Name: "fk_child_parent", FromSchema: "public", FromTable: "child", ToSchema: "public", ToTable: "parent", Pairs: []erd.ColumnPair{{From: "parent_id", To: "id"}},
	}}}
	graph, err := erd.BuildGraph(schema, erd.TableRef{Schema: "public", Name: "parent"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	canvas := NewERDCanvas(graph, ERDCanvasCallbacks{})
	canvas.SetRect(0, 0, 100, 30)
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	screen.SetSize(100, 30)
	canvas.Draw(screen)

	foundParent, foundChild, foundConnector, foundManyCardinality := false, false, false, false
	for y := 0; y < 30; y++ {
		for x := 0; x < 100; x++ {
			r, _, _, _ := screen.GetContent(x, y)
			foundParent = foundParent || r == 'p'
			foundChild = foundChild || r == 'c'
			foundConnector = foundConnector || r == '▶' || r == '◀'
			foundManyCardinality = foundManyCardinality || r == '*'
		}
	}
	if !foundParent || !foundChild || !foundConnector || !foundManyCardinality {
		t.Fatalf("canvas did not draw entities, connector, and safe cardinality markers (parent=%v child=%v connector=%v many=%v)", foundParent, foundChild, foundConnector, foundManyCardinality)
	}
	if got := canvas.CurrentEntity(); got != graph.Root {
		t.Fatalf("initial selected entity = %+v, want root %+v", got, graph.Root)
	}
	canvas.captureInput(tcell.NewEventKey(tcell.KeyRune, 'j', tcell.ModNone))
	if got := canvas.CurrentEntity(); got.Name != "child" {
		t.Fatalf("j selected %+v, want child", got)
	}
	canvas.captureInput(tcell.NewEventKey(tcell.KeyRune, 'c', tcell.ModNone))
	if canvas.showCols {
		t.Fatal("c did not fold entity columns")
	}
}

func TestERDCanvasExpandsAndClosesThroughCallbacks(t *testing.T) {
	table := erd.Table{Schema: "public", Name: "users"}
	graph, err := erd.BuildGraph(erd.Schema{Tables: []erd.Table{table}}, erd.TableRef{Schema: table.Schema, Name: table.Name}, 1)
	if err != nil {
		t.Fatal(err)
	}
	var expanded erd.TableRef
	closed := false
	canvas := NewERDCanvas(graph, ERDCanvasCallbacks{
		OnExpand: func(ref erd.TableRef) { expanded = ref },
		OnClose:  func() { closed = true },
	})
	canvas.captureInput(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
	if expanded != graph.Root {
		t.Fatalf("expand callback got %+v, want %+v", expanded, graph.Root)
	}
	canvas.captureInput(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
	if !closed {
		t.Fatal("Escape did not invoke close callback")
	}
	if got := appKeymapCommand(tcell.NewEventKey(tcell.KeyRune, 'j', tcell.ModNone)); got != commands.ERDSelectNext {
		t.Fatalf("default ERD group command for j = %s", got)
	}
}

func TestERDCanvasReservesSpaceForSelfReferenceAtCanvasEdge(t *testing.T) {
	table := erd.Table{Schema: "public", Name: "employees", Columns: []erd.Column{{Name: "id", Type: "integer"}, {Name: "manager_id", Type: "integer"}}, PrimaryKey: []string{"id"}}
	graph, err := erd.BuildGraph(erd.Schema{
		Tables:      []erd.Table{table},
		ForeignKeys: []erd.ForeignKey{{Name: "fk_manager", FromSchema: table.Schema, FromTable: table.Name, ToSchema: table.Schema, ToTable: table.Name, Pairs: []erd.ColumnPair{{From: "manager_id", To: "id"}}}},
	}, erd.TableRef{Schema: table.Schema, Name: table.Name}, 1)
	if err != nil {
		t.Fatal(err)
	}
	canvas := NewERDCanvas(graph, ERDCanvasCallbacks{})
	position := canvas.layout.Entities[0]
	if canvas.layout.Width < position.X+position.Width+4 || canvas.layout.Height < position.Y+position.Height+2 {
		t.Fatalf("layout bounds %+v do not reserve the self-reference connector around entity %+v", canvas.layout, position)
	}
}

func appKeymapCommand(event *tcell.EventKey) commands.Command {
	return app.Keymaps.Group(app.ERDGroup).Resolve(event)
}
