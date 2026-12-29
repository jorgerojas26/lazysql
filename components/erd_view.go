package components

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/commands"
	"github.com/jorgerojas26/lazysql/drivers"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

const (
	pageNameERDView   = "ERDView"
	pageNameERDPicker = "ERDPicker"
	pageNameERDDetail = "ERDDetail"
)

// showERD opens the ERD graph for a table. An empty tableName means the
// database was selected, so a table picker is shown first.
func (home *Home) showERD(database, tableSchema, tableName string) {
	if database == "" {
		return
	}
	if home.DBDriver.GetProvider() == drivers.DriverMySQL && tableName != "" {
		tableSchema = database
	}
	ctx, cancel := context.WithCancel(app.App.Context())
	if tableName != "" {
		root := erd.TableRef{Schema: tableSchema, Name: tableName}
		graphView := newERDGraphView(ctx, home, database, erd.Schema{Database: database}, erd.Graph{Database: database, Root: root}, cancel)
		graphView.setLoading("Loading relationships for " + displayERDTableName(database, root.Schema, root.Name) + "…")
		mainPages.AddPage(pageNameERDView, graphView.page, true, true)
		App.SetFocus(graphView.canvas)
		go func() {
			progress := func(p erdLoadProgress) {
				text := describeERDLoadProgress(database, p)
				App.QueueUpdateDraw(func() {
					if ctx.Err() != nil {
						return
					}
					graphView.setLoading(text)
				})
			}
			schema, graph, err := home.loadERDGraph(ctx, database, root, app.App.ERDSettings().InitialDepth, progress)
			App.QueueUpdateDraw(func() {
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					graphView.failed(err)
					return
				}
				graphView.loaded(schema, graph)
			})
		}()
		return
	}

	closePicker := func() {
		mainPages.RemovePage(pageNameERDPicker)
		cancel()
		if home.Tree != nil {
			App.SetFocus(home.Tree)
		}
	}
	picker := newERDPicker(database, func(ref erd.TableRef) {
		mainPages.RemovePage(pageNameERDPicker)
		cancel()
		home.showERD(database, ref.Schema, ref.Name)
	}, closePicker)
	picker.onHelp = home.showHelp
	mainPages.AddPage(pageNameERDPicker, picker, true, true)
	App.SetFocus(picker.table)
	go func() {
		var schema erd.Schema
		var err error
		loader, ok := home.DBDriver.(erd.Loader)
		if !ok {
			err = fmt.Errorf("ERD metadata is not supported by this driver")
		} else {
			schema, err = loader.GetERDSchema(ctx, database)
		}
		App.QueueUpdateDraw(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				picker.setStatus("Could not load ERD: " + err.Error())
				return
			}
			picker.setSchema(schema)
		})
	}()
}

type erdLoadProgress struct {
	Layer       int
	TotalLayers int
	Done        int
	Total       int
	Table       string
}

func describeERDLoadProgress(database string, progress erdLoadProgress) string {
	if progress.Layer <= 1 && progress.Total <= 1 {
		return "Loading relationships for " + displayERDTableName(database, "", progress.Table) + "…"
	}
	return fmt.Sprintf("Loading relationships · layer %d/%d · %d/%d tables", progress.Layer, progress.TotalLayers, min(progress.Done+1, progress.Total), progress.Total)
}

func (home *Home) loadERDGraph(ctx context.Context, database string, root erd.TableRef, depth int, progress func(erdLoadProgress)) (erd.Schema, erd.Graph, error) {
	report := func(value erdLoadProgress) {
		if progress != nil {
			progress(value)
		}
	}
	totalLayers := max(depth, 1)
	report(erdLoadProgress{Layer: 1, TotalLayers: totalLayers, Total: 1, Table: root.Name})
	schema, err := home.loadERDNeighborhood(ctx, database, root)
	if err != nil {
		return erd.Schema{}, erd.Graph{}, err
	}
	graphDepth := min(depth, 1)
	graph, err := erd.BuildGraph(schema, root, graphDepth)
	if err != nil || depth <= 1 {
		return schema, graph, err
	}
	for currentDepth := 1; currentDepth < depth; currentDepth++ {
		frontier := make([]erd.TableRef, 0)
		for _, entity := range graph.Entities {
			if entity.Depth == currentDepth {
				frontier = append(frontier, erd.TableRef{Schema: entity.Table.Schema, Name: entity.Table.Name})
			}
		}
		if len(frontier) == 0 {
			break
		}
		for index, ref := range frontier {
			if err := ctx.Err(); err != nil {
				return erd.Schema{}, erd.Graph{}, err
			}
			report(erdLoadProgress{Layer: currentDepth + 1, TotalLayers: totalLayers, Done: index, Total: len(frontier), Table: ref.Name})
			neighborhood, err := home.loadERDNeighborhood(ctx, database, ref)
			if err != nil {
				return erd.Schema{}, erd.Graph{}, err
			}
			schema, err = erd.MergeSchemas(schema, neighborhood)
			if err != nil {
				return erd.Schema{}, erd.Graph{}, err
			}
		}
		graph, err = erd.BuildGraph(schema, root, currentDepth+1)
		if err != nil {
			return erd.Schema{}, erd.Graph{}, err
		}
	}
	return schema, graph, nil
}

type erdDetailView struct {
	*tview.Flex
	text *tview.TextView
}

func newERDDetailView(schema erd.Schema, table erd.Table, onClose, onHelp func()) *erdDetailView {
	name := displayERDTableName(schema.Database, table.Schema, table.Name)
	text := tview.NewTextView().SetScrollable(true).SetWrap(true)
	text.SetBorder(true).SetTitle(" Details · " + name)
	text.SetBorderColor(app.Styles.PrimaryTextColor)
	content := "Columns\n" + formatERDEntity(schema, table) + "\nRelationships\n" + formatERDRelations(schema, table)
	text.SetText(content)

	hint := tview.NewTextView().
		SetText(fmt.Sprintf("j/k scroll · %s/Esc close", erdKeyForCommand(commands.ERDDetails))).
		SetTextAlign(tview.AlignCenter).
		SetTextColor(app.Styles.TertiaryTextColor)

	view := &erdDetailView{Flex: tview.NewFlex().SetDirection(tview.FlexRow), text: text}
	view.AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexColumn).
			AddItem(nil, 0, 1, false).
			AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
				AddItem(text, 0, 1, true).
				AddItem(hint, 1, 0, false), 0, 3, true).
			AddItem(nil, 0, 1, false), 0, 3, true).
		AddItem(nil, 0, 1, false)

	text.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape || event.Rune() == 'q' || app.Keymaps.Group(app.ERDGroup).Resolve(event) == commands.ERDDetails {
			onClose()
			return nil
		}
		if app.Keymaps.Group(app.HomeGroup).Resolve(event) == commands.HelpPopup {
			if onHelp != nil {
				onHelp()
			}
			return nil
		}
		if event.Key() == tcell.KeyRune && (event.Rune() == 'j' || event.Rune() == 'k') {
			row, col := text.GetScrollOffset()
			if event.Rune() == 'j' {
				row++
			} else if row > 0 {
				row--
			}
			text.ScrollTo(row, col)
			return nil
		}
		return event
	})
	return view
}

func formatERDEntity(schema erd.Schema, table erd.Table) string {
	var out strings.Builder
	fmt.Fprintf(&out, "%-8s %-28s %-20s %s\n", "KEYS", "COLUMN", "DATA TYPE", "NULL ALLOWED")
	fkColumns := map[string]bool{}
	for _, fk := range schema.ForeignKeys {
		if fk.FromSchema == table.Schema && fk.FromTable == table.Name {
			for _, pair := range fk.Pairs {
				fkColumns[pair.From] = true
			}
		}
	}
	if len(table.Columns) == 0 {
		return "No visible columns.\n"
	}
	for _, column := range table.Columns {
		keys := make([]string, 0, 2)
		for _, pk := range table.PrimaryKey {
			if pk == column.Name {
				keys = append(keys, "PK")
			}
		}
		if fkColumns[column.Name] {
			keys = append(keys, "FK")
		}
		isPrimary := containsERDColumn(table.PrimaryKey, column.Name)
		if !isPrimary && isUniqueERDColumn(table, column.Name) {
			keys = append(keys, "UQ")
		}
		nullAllowed := "No"
		if column.Nullable {
			nullAllowed = "Yes"
		}
		fmt.Fprintf(&out, "%-8s %-28s %-20s %s\n", strings.Join(keys, "/"), displayERDIdentifier(column.Name), column.Type, nullAllowed)
	}
	return out.String()
}

func formatERDRelations(schema erd.Schema, table erd.Table) string {
	var out strings.Builder
	write := func(fk erd.ForeignKey, outgoing bool) {
		source := displayERDTableName(schema.Database, fk.FromSchema, fk.FromTable)
		target := displayERDTableName(schema.Database, fk.ToSchema, fk.ToTable)
		cardinalities, _ := erd.Cardinality(schema, fk)
		if outgoing {
			fmt.Fprintf(&out, "OUTGOING · %s → %s\n", source, target)
			fmt.Fprintf(&out, "  Per %s row → %s rows: %s.\n", source, target, describeERDMultiplicity(cardinalities.SourceToTarget))
		} else {
			fmt.Fprintf(&out, "INCOMING · %s → %s\n", source, target)
			fmt.Fprintf(&out, "  Per %s row ← %s rows: %s.\n", target, source, describeERDMultiplicity(cardinalities.TargetToSource))
		}
		fromColumns := make([]string, 0, len(fk.Pairs))
		toColumns := make([]string, 0, len(fk.Pairs))
		for _, pair := range fk.Pairs {
			fromColumns = append(fromColumns, displayERDIdentifier(pair.From))
			toColumns = append(toColumns, displayERDIdentifier(pair.To))
		}
		fmt.Fprintf(&out, "  FK columns: %s → %s\n", strings.Join(fromColumns, ", "), strings.Join(toColumns, ", "))
		if fk.Name != "" {
			fmt.Fprintf(&out, "  Constraint: %s\n", displayERDIdentifier(fk.Name))
		}
		out.WriteByte('\n')
	}
	for _, fk := range schema.ForeignKeys {
		if fk.FromSchema == table.Schema && fk.FromTable == table.Name {
			write(fk, true)
		}
	}
	for _, fk := range schema.ForeignKeys {
		if fk.ToSchema == table.Schema && fk.ToTable == table.Name {
			write(fk, false)
		}
	}
	if out.Len() == 0 {
		return "No declared foreign keys connect this table.\n"
	}
	return out.String()
}

func describeERDMultiplicity(value erd.Multiplicity) string {
	switch value {
	case erd.MultiplicityExactlyOne:
		return "1 (exactly one)"
	case erd.MultiplicityZeroOrOne:
		return "0..1 (zero or one; optional)"
	case erd.MultiplicityZeroOrMany:
		return "0..* (zero or more)"
	case erd.MultiplicityOneOrMany:
		return "1..* (one or more)"
	default:
		return "? (unknown; metadata is insufficient)"
	}
}

func displayERDTableName(database, schema, name string) string {
	if schema == "" || schema == database || schema == "public" {
		return displayERDIdentifier(name)
	}
	return displayERDIdentifier(schema) + "." + displayERDIdentifier(name)
}

func displayERDIdentifier(name string) string {
	for index, r := range name {
		valid := r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || index > 0 && r >= '0' && r <= '9'
		if !valid {
			return strconv.Quote(name)
		}
	}
	if name == "" {
		return strconv.Quote(name)
	}
	return name
}
