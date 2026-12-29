package components

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/commands"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

func TestERDCanvasDrawsConnectedEntityBoxesAndSupportsNavigation(t *testing.T) {
	parent := erd.Table{Schema: "public", Name: "parent", Columns: []erd.Column{{Name: "id", Type: "integer", NullabilityKnown: true}}, PrimaryKey: []string{"id"}, KeysKnown: true}
	child := erd.Table{Schema: "public", Name: "child", Columns: []erd.Column{{Name: "parent_id", Type: "integer", NullabilityKnown: true}}, KeysKnown: true}
	schema := erd.Schema{Database: "shop", Tables: []erd.Table{parent, child}, ForeignKeys: []erd.ForeignKey{{
		Name: "fk_child_parent", FromSchema: "public", FromTable: "child", ToSchema: "public", ToTable: "parent", Pairs: []erd.ColumnPair{{From: "parent_id", To: "id"}},
	}}}
	graph, err := erd.BuildGraph(schema, erd.TableRef{Schema: "public", Name: "parent"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	canvas := NewERDCanvas(graph, *app.DefaultERDSettings(), ERDCanvasCallbacks{})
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

func TestERDCanvasDefaultsToCompactMetadataAndTogglesDetails(t *testing.T) {
	users := erd.Table{
		Schema: "public", Name: "users",
		Columns:    []erd.Column{{Name: "id", Type: "integer"}, {Name: "email", Type: "varchar(255)"}},
		PrimaryKey: []string{"id"}, UniqueConstraints: []erd.UniqueConstraint{{Name: "uq_email", Columns: []string{"email"}}},
	}
	orders := erd.Table{Schema: "public", Name: "orders", Columns: []erd.Column{{Name: "user_id", Type: "integer", Nullable: true}}}
	graph, err := erd.BuildGraph(erd.Schema{
		Tables:      []erd.Table{users, orders},
		ForeignKeys: []erd.ForeignKey{{Name: "fk_order_user", FromSchema: "public", FromTable: "orders", ToSchema: "public", ToTable: "users", Pairs: []erd.ColumnPair{{From: "user_id", To: "id"}}}},
	}, erd.TableRef{Schema: "public", Name: "users"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	settings := *app.DefaultERDSettings()
	var savedTypes, savedNullability bool
	canvas := NewERDCanvas(graph, settings, ERDCanvasCallbacks{OnDisplayOptionsChanged: func(types, nullability bool) {
		savedTypes, savedNullability = types, nullability
	}})
	if canvas.showDataTypes || canvas.showNullability || !canvas.showKeyMarkers {
		t.Fatalf("default display options are not compact: types=%t nullability=%t keys=%t", canvas.showDataTypes, canvas.showNullability, canvas.showKeyMarkers)
	}
	compactWidth := canvas.layout.Width
	screen := drawERDCanvas(t, canvas)
	for _, hidden := range []string{"integer", "varchar", "NULL", "NOT NULL"} {
		if strings.Contains(screen, hidden) {
			t.Errorf("compact ERD unexpectedly displays %q:\n%s", hidden, screen)
		}
	}
	for _, visible := range []string{"PK", "FK", "UQ", "user_id", "email"} {
		if !strings.Contains(screen, visible) {
			t.Errorf("compact ERD is missing %q:\n%s", visible, screen)
		}
	}
	canvas.captureInput(tcell.NewEventKey(tcell.KeyRune, 't', tcell.ModNone))
	if canvas.layout.Width <= compactWidth {
		t.Fatalf("layout width did not grow when data types were enabled: compact=%d expanded=%d", compactWidth, canvas.layout.Width)
	}
	if !savedTypes || savedNullability {
		t.Fatalf("type toggle callback = %t/%t", savedTypes, savedNullability)
	}
	screen = drawERDCanvas(t, canvas)
	if !strings.Contains(screen, "integer") || strings.Contains(screen, "NOT NULL") {
		t.Fatalf("type-only view is incorrect:\n%s", screen)
	}
	canvas.captureInput(tcell.NewEventKey(tcell.KeyRune, 'n', tcell.ModNone))
	if !savedTypes || !savedNullability {
		t.Fatalf("nullability toggle callback = %t/%t", savedTypes, savedNullability)
	}
	screen = drawERDCanvas(t, canvas)
	if !strings.Contains(screen, "NOT NULL") || !strings.Contains(screen, "NULL") {
		t.Fatalf("verbose view does not show nullability:\n%s", screen)
	}
	mermaid, err := erd.RenderMermaid(graph)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mermaid, "varchar(255)") || !strings.Contains(mermaid, "NOT NULL") {
		t.Fatalf("compact canvas options affected complete Mermaid export:\n%s", mermaid)
	}
	settings.ShowKeyMarkers = false
	withoutMarkers := NewERDCanvas(graph, settings, ERDCanvasCallbacks{})
	screen = drawERDCanvas(t, withoutMarkers)
	for _, marker := range []string{"PK", "FK", "UQ"} {
		if strings.Contains(screen, marker) {
			t.Fatalf("disabled key markers still show %q:\n%s", marker, screen)
		}
	}
}

func TestERDCanvasTruncatesLongNamesWithoutChangingMetadata(t *testing.T) {
	longName := strings.Repeat("very_long_column_", 6)
	table := erd.Table{Schema: "public", Name: "events", Columns: []erd.Column{{Name: longName, Type: "text"}}}
	graph, err := erd.BuildGraph(erd.Schema{Tables: []erd.Table{table}}, erd.TableRef{Schema: table.Schema, Name: table.Name}, 0)
	if err != nil {
		t.Fatal(err)
	}
	canvas := NewERDCanvas(graph, *app.DefaultERDSettings(), ERDCanvasCallbacks{})
	screen := drawERDCanvas(t, canvas)
	if !strings.Contains(screen, "…") {
		t.Fatalf("long column name was not truncated visually:\n%s", screen)
	}
	if got := canvas.graph.Entities[0].Table.Columns[0].Name; got != longName {
		t.Fatalf("display truncation changed the metadata name to %q", got)
	}
}

func TestERDCanvasSeparatesOptionalAndUnknownCardinalityMarkers(t *testing.T) {
	for _, tc := range []struct {
		value erd.Multiplicity
		want  rune
	}{
		{erd.MultiplicityExactlyOne, '1'},
		{erd.MultiplicityZeroOrOne, 'o'},
		{erd.MultiplicityZeroOrMany, '*'},
		{erd.MultiplicityUnknown, '?'},
	} {
		if got := cardinalityMarker(tc.value); got != tc.want {
			t.Errorf("cardinalityMarker(%q) = %q, want %q", tc.value, got, tc.want)
		}
	}
}

func drawERDCanvas(t *testing.T, canvas *ERDCanvas) string {
	t.Helper()
	canvas.SetRect(0, 0, 100, 20)
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	screen.SetSize(100, 20)
	canvas.Draw(screen)
	var output strings.Builder
	for y := 0; y < 20; y++ {
		for x := 0; x < 100; x++ {
			r, _, _, _ := screen.GetContent(x, y)
			if r != 0 {
				output.WriteRune(r)
			}
		}
		output.WriteByte('\n')
	}
	return output.String()
}

func TestERDCanvasExpandsAndClosesThroughCallbacks(t *testing.T) {
	table := erd.Table{Schema: "public", Name: "users"}
	graph, err := erd.BuildGraph(erd.Schema{Tables: []erd.Table{table}}, erd.TableRef{Schema: table.Schema, Name: table.Name}, 1)
	if err != nil {
		t.Fatal(err)
	}
	var expanded erd.TableRef
	closed := false
	canvas := NewERDCanvas(graph, *app.DefaultERDSettings(), ERDCanvasCallbacks{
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

func TestERDCanvasQuitAndHelpKeys(t *testing.T) {
	table := erd.Table{Schema: "public", Name: "users"}
	graph, err := erd.BuildGraph(erd.Schema{Tables: []erd.Table{table}}, erd.TableRef{Schema: table.Schema, Name: table.Name}, 1)
	if err != nil {
		t.Fatal(err)
	}
	closed, helped := false, false
	canvas := NewERDCanvas(graph, *app.DefaultERDSettings(), ERDCanvasCallbacks{
		OnClose: func() { closed = true },
		OnHelp:  func() { helped = true },
	})
	canvas.captureInput(tcell.NewEventKey(tcell.KeyRune, 'q', tcell.ModNone))
	if !closed {
		t.Fatal("q did not close the diagram")
	}
	canvas.captureInput(tcell.NewEventKey(tcell.KeyRune, '?', tcell.ModNone))
	if !helped {
		t.Fatal("? did not open help")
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
	canvas := NewERDCanvas(graph, *app.DefaultERDSettings(), ERDCanvasCallbacks{})
	position := canvas.layout.Entities[0]
	if canvas.layout.Width < position.X+position.Width+4 || canvas.layout.Height < position.Y+position.Height+2 {
		t.Fatalf("layout bounds %+v do not reserve the self-reference connector around entity %+v", canvas.layout, position)
	}
}

func appKeymapCommand(event *tcell.EventKey) commands.Command {
	return app.Keymaps.Group(app.ERDGroup).Resolve(event)
}

func TestERDCanvasMoveSelectionFollowsSpatialOrder(t *testing.T) {
	tables := []erd.Table{
		{Schema: "public", Name: "a"},
		{Schema: "public", Name: "m"},
		{Schema: "public", Name: "z"},
	}
	graph := erd.Graph{Root: erd.TableRef{Schema: "public", Name: "a"}, Entities: []erd.GraphEntity{{Table: tables[0]}, {Table: tables[1]}, {Table: tables[2]}}}
	positions := []erd.EntityPosition{
		{Table: tables[0], X: 0, Y: 0, Width: 10, Height: 3},
		{Table: tables[2], X: 0, Y: 5, Width: 10, Height: 3},
		{Table: tables[1], X: 0, Y: 10, Width: 10, Height: 3},
	}
	canvas := &ERDCanvas{Box: tview.NewBox(), graph: graph, layout: erd.DiagramLayout{Entities: positions}, positionsByTable: map[string]erd.EntityPosition{}}
	for _, position := range positions {
		canvas.positionsByTable[erdTableKey(position.Table.Schema, position.Table.Name)] = position
	}
	canvas.selected = erd.TableRef{Schema: "public", Name: "a"}
	canvas.moveSelection(1)
	if got := canvas.selected.Name; got != "z" {
		t.Fatalf("first spatial move selected %q, want z", got)
	}
	canvas.moveSelection(1)
	if got := canvas.selected.Name; got != "m" {
		t.Fatalf("second spatial move selected %q, want m", got)
	}
}
