package components

import (
	"context"
	"strings"
	"testing"

	"github.com/jorgerojas26/lazysql/drivers"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

type erdNeighborhoodTestDriver struct {
	drivers.Driver
	schema erd.Schema
	calls  []erd.TableRef
}

func (driver *erdNeighborhoodTestDriver) GetProvider() string { return drivers.DriverPostgres }

func (driver *erdNeighborhoodTestDriver) GetERDNeighborhood(ctx context.Context, database string, table erd.TableRef) (erd.Schema, error) {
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

	_, shallow, err := home.loadERDGraph(context.Background(), "shop", erd.TableRef{Schema: "public", Name: "root"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(shallow.Entities) != 2 || len(driver.calls) != 1 {
		t.Fatalf("depth-one graph loaded %d entities with %d metadata calls", len(shallow.Entities), len(driver.calls))
	}

	deepDriver := &erdNeighborhoodTestDriver{schema: driver.schema}
	deepHome := &Home{DBDriver: deepDriver}
	_, deep, err := deepHome.loadERDGraph(context.Background(), "shop", erd.TableRef{Schema: "public", Name: "root"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(deep.Entities) != 3 || deep.Depth != 2 {
		t.Fatalf("depth-two graph = depth %d with %d entities", deep.Depth, len(deep.Entities))
	}
	if len(deepDriver.calls) != 2 {
		t.Fatalf("depth-two graph made %d neighborhood calls, want root and its direct neighbor", len(deepDriver.calls))
	}
}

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
	if !strings.Contains(relations, "OUTGOING · assignment → User") || !strings.Contains(relations, "FK columns: userId → id") {
		t.Fatalf("relationship details missing concise table or column names: %s", relations)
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
