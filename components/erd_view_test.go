package components

import (
	"context"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/drivers"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

type erdNeighborhoodTestDriver struct {
	drivers.Driver
	schema erd.Schema
	calls  []erd.TableRef
}

func (driver *erdNeighborhoodTestDriver) GetProvider() string { return drivers.DriverPostgres }

func (driver *erdNeighborhoodTestDriver) GetERDNeighborhood(ctx context.Context, _ string, table erd.TableRef) (erd.Schema, error) {
	if err := ctx.Err(); err != nil {
		return erd.Schema{}, err
	}
	driver.calls = append(driver.calls, table)
	return erd.ConnectedSchema(driver.schema, table.Schema, table.Name)
}

func TestLoadERDGraphHonorsConfiguredInitialDepthIncrementally(t *testing.T) {
	root := erd.Table{Schema: "public", Name: "root", Columns: []erd.Column{{Name: "id", Type: "integer"}}}
	middle := erd.Table{Schema: "public", Name: "middle", Columns: []erd.Column{{Name: "id", Type: "integer"}, {Name: "root_id", Type: "integer"}}}
	leaf := erd.Table{Schema: "public", Name: "leaf", Columns: []erd.Column{{Name: "middle_id", Type: "integer"}}}
	driver := &erdNeighborhoodTestDriver{schema: erd.Schema{
		Database: "shop",
		Tables:   []erd.Table{root, middle, leaf},
		ForeignKeys: []erd.ForeignKey{
			{Name: "fk_middle_root", FromSchema: "public", FromTable: "middle", ToSchema: "public", ToTable: "root", Pairs: []erd.ColumnPair{{From: "root_id", To: "id"}}},
			{Name: "fk_leaf_middle", FromSchema: "public", FromTable: "leaf", ToSchema: "public", ToTable: "middle", Pairs: []erd.ColumnPair{{From: "middle_id", To: "id"}}},
		},
	}}
	home := &Home{DBDriver: driver}

	_, shallow, err := home.loadERDGraph(context.Background(), "shop", erd.TableRef{Schema: "public", Name: "root"}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(shallow.Entities) != 2 || len(driver.calls) != 1 {
		t.Fatalf("depth-one graph loaded %d entities with %d metadata calls", len(shallow.Entities), len(driver.calls))
	}

	deepDriver := &erdNeighborhoodTestDriver{schema: driver.schema}
	deepHome := &Home{DBDriver: deepDriver}
	var pendingProgress []erdLoadProgress
	_, deep, err := deepHome.loadERDGraph(context.Background(), "shop", erd.TableRef{Schema: "public", Name: "root"}, 2, func(progress erdLoadProgress) {
		pendingProgress = append(pendingProgress, progress)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(deep.Entities) != 3 || deep.Depth != 2 {
		t.Fatalf("depth-two graph = depth %d with %d entities", deep.Depth, len(deep.Entities))
	}
	if len(deepDriver.calls) != 2 {
		t.Fatalf("depth-two graph made %d neighborhood calls, want root and its direct neighbor", len(deepDriver.calls))
	}
	if len(pendingProgress) == 0 {
		t.Fatal("loading a depth-two graph reported no progress")
	}
	last := pendingProgress[len(pendingProgress)-1]
	if last.Layer != 2 || last.TotalLayers != 2 || last.Total != 1 || last.Table == "" {
		t.Fatalf("last progress before loading layer two = %+v", last)
	}
}

func TestERDCanvasShowsPlaceholderWhileLoading(t *testing.T) {
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	screen.SetSize(80, 24)
	canvas := NewERDCanvas(erd.Graph{}, *app.DefaultERDSettings(), ERDCanvasCallbacks{})
	canvas.SetRect(0, 0, 80, 24)
	canvas.SetPlaceholder("Loading relationships for Rol…")
	canvas.Draw(screen)
	screen.Show()
	if !simulationScreenContains(screen, "Loading relationships for Rol…") {
		t.Fatal("empty ERD canvas did not render its loading placeholder")
	}
}

func simulationScreenContains(screen tcell.SimulationScreen, want string) bool {
	cells, width, height := screen.GetContents()
	lines := make([]string, height)
	for row := 0; row < height; row++ {
		runes := make([]rune, 0, width)
		for col := 0; col < width; col++ {
			cell := cells[row*width+col]
			if len(cell.Runes) == 0 {
				runes = append(runes, ' ')
				continue
			}
			runes = append(runes, cell.Runes...)
		}
		lines[row] = string(runes)
	}
	return strings.Contains(strings.Join(lines, "\n"), want)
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
	if !strings.Contains(relations, "OUTGOING · assignment → User") || !strings.Contains(relations, "FK columns: userId → id") {
		t.Fatalf("relationship details missing concise table or column names: %s", relations)
	}
}

func TestERDPickerOpensHighlightedTableDiagram(t *testing.T) {
	rol := erd.Table{Schema: "public", Name: "Rol", Columns: []erd.Column{{Name: "id", Type: "int"}}}
	user := erd.Table{Schema: "public", Name: "User", Columns: []erd.Column{{Name: "rol_id", Type: "int"}}}
	schema := erd.Schema{
		Database: "core_system",
		Tables:   []erd.Table{rol, user},
		ForeignKeys: []erd.ForeignKey{{
			Name: "User_Rol", FromSchema: "public", FromTable: "User", ToSchema: "public", ToTable: "Rol",
			Pairs: []erd.ColumnPair{{From: "rol_id", To: "id"}},
		}},
	}
	var opened []erd.TableRef
	var cancelled bool
	picker := newERDPicker("core_system", func(ref erd.TableRef) { opened = append(opened, ref) }, func() { cancelled = true })
	picker.setSchema(schema)

	picker.table.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(tview.Primitive) {})
	picker.table.InputHandler()(tcell.NewEventKey(tcell.KeyRune, 'j', tcell.ModNone), func(tview.Primitive) {})
	picker.table.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(tview.Primitive) {})
	picker.table.InputHandler()(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), func(tview.Primitive) {})

	if len(opened) != 2 {
		t.Fatalf("Enter opened %d diagrams, want 2", len(opened))
	}
	if opened[0] != (erd.TableRef{Schema: "public", Name: "Rol"}) {
		t.Errorf("first Enter opened %+v, want highlighted Rol", opened[0])
	}
	if opened[1] != (erd.TableRef{Schema: "public", Name: "User"}) {
		t.Errorf("second Enter opened %+v, want highlighted User", opened[1])
	}
	if !cancelled {
		t.Error("Escape did not cancel the picker")
	}
}

func TestERDPickerOpensHelp(t *testing.T) {
	helped := false
	picker := newERDPicker("shop", func(erd.TableRef) {}, func() {})
	picker.onHelp = func() { helped = true }
	picker.setSchema(erd.Schema{Database: "shop", Tables: []erd.Table{{Schema: "public", Name: "orders"}}})
	picker.table.InputHandler()(tcell.NewEventKey(tcell.KeyRune, '?', tcell.ModNone), func(tview.Primitive) {})
	if !helped {
		t.Fatal("? did not open help from the picker")
	}
}

func TestERDPickerFiltersTablesByName(t *testing.T) {
	picker := newERDPicker("shop", func(erd.TableRef) {}, func() {})
	picker.setSchema(erd.Schema{Database: "shop", Tables: []erd.Table{
		{Schema: "public", Name: "orders"},
		{Schema: "public", Name: "customers"},
	}})

	picker.filter.SetText("cust")

	if len(picker.visible) != 1 {
		t.Fatalf("filter kept %d tables, want 1", len(picker.visible))
	}
	if got := picker.table.GetCell(1, 0).Text; got != "customers" {
		t.Errorf("filtered row = %q, want customers", got)
	}
	if got := picker.table.GetCell(1, 1).Text; got != "0" {
		t.Errorf("column count cell = %q, want 0", got)
	}
}

func TestERDDetailViewShowsEntityColumnsAndRelationships(t *testing.T) {
	rol := erd.Table{Schema: "public", Name: "Rol", Columns: []erd.Column{{Name: "id", Type: "int"}}}
	user := erd.Table{Schema: "public", Name: "User", Columns: []erd.Column{{Name: "rol_id", Type: "int"}}}
	schema := erd.Schema{
		Database: "core_system",
		Tables:   []erd.Table{rol, user},
		ForeignKeys: []erd.ForeignKey{{
			Name: "User_Rol", FromSchema: "public", FromTable: "User", ToSchema: "public", ToTable: "Rol",
			Pairs: []erd.ColumnPair{{From: "rol_id", To: "id"}},
		}},
	}
	closed, helped := false, false
	detail := newERDDetailView(schema, user, func() { closed = true }, func() { helped = true })

	content := detail.text.GetText(true)
	for _, want := range []string{"Columns", "rol_id", "Relationships", "OUTGOING · User → Rol", "Constraint: User_Rol"} {
		if !strings.Contains(content, want) {
			t.Errorf("detail view missing %q:\n%s", want, content)
		}
	}
	detail.text.InputHandler()(tcell.NewEventKey(tcell.KeyRune, '?', tcell.ModNone), func(tview.Primitive) {})
	if !helped {
		t.Error("? did not open help from the detail view")
	}
	detail.text.InputHandler()(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), func(tview.Primitive) {})
	if !closed {
		t.Error("Escape did not close the detail view")
	}
}

func TestERDRelationsExplainDirectionAndCardinality(t *testing.T) {
	parent := erd.Table{
		Schema: "public", Name: "tb_movimiento_caja",
		Columns: []erd.Column{{Name: "id", NullabilityKnown: true}}, PrimaryKey: []string{"id"}, KeysKnown: true,
	}
	child := erd.Table{
		Schema: "public", Name: "tb_pago_cliente",
		Columns: []erd.Column{
			{Name: "caja_id", Nullable: true, NullabilityKnown: true},
			{Name: "cliente_id", Nullable: false, NullabilityKnown: true},
		}, KeysKnown: true,
	}
	fk := erd.ForeignKey{
		Name: "fk_pago_caja", FromSchema: "public", FromTable: child.Name, ToSchema: "public", ToTable: parent.Name,
		Pairs: []erd.ColumnPair{{From: "caja_id", To: "id"}},
	}
	schema := erd.Schema{Database: "shop", Tables: []erd.Table{parent, child}, ForeignKeys: []erd.ForeignKey{fk}}

	outgoing := formatERDRelations(schema, child)
	for _, want := range []string{
		"OUTGOING · tb_pago_cliente → tb_movimiento_caja",
		"Per tb_pago_cliente row → tb_movimiento_caja rows: 0..1 (zero or one; optional).",
		"FK columns: caja_id → id",
		"Constraint: fk_pago_caja",
	} {
		if !strings.Contains(outgoing, want) {
			t.Errorf("outgoing relationship missing %q:\n%s", want, outgoing)
		}
	}

	incoming := formatERDRelations(schema, parent)
	for _, want := range []string{
		"INCOMING · tb_pago_cliente → tb_movimiento_caja",
		"Per tb_movimiento_caja row ← tb_pago_cliente rows: 0..* (zero or more).",
	} {
		if !strings.Contains(incoming, want) {
			t.Errorf("incoming relationship missing %q:\n%s", want, incoming)
		}
	}
}

func TestERDColumnDetailsUseReadableNullAndUniqueLabels(t *testing.T) {
	table := erd.Table{
		Schema: "public", Name: "customer",
		Columns:           []erd.Column{{Name: "id", Type: "int"}, {Name: "email", Type: "varchar", Nullable: true}},
		PrimaryKey:        []string{"id"},
		UniqueConstraints: []erd.UniqueConstraint{{Name: "uq_customer_email", Columns: []string{"email"}}},
	}
	content := formatERDEntity(erd.Schema{}, table)
	for _, want := range []string{"NULL ALLOWED", "PK", "UQ", "id", "email", "No", "Yes"} {
		if !strings.Contains(content, want) {
			t.Errorf("column view missing %q:\n%s", want, content)
		}
	}
}
