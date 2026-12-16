package components

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/drivers"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

const pageNameERDView = "ERDView"

type erdBrowser struct {
	*tview.Flex
	schema       erd.Schema
	tables       []erd.Table
	list         *tview.List
	columns      *tview.TextView
	relations    *tview.TextView
	focusTargets []tview.Primitive
	focusIndex   int
	onClose      func()
}

// showERD opens an in-app, scrollable view. An empty tableName means the full
// database; otherwise the view contains the table and its direct FK neighbors.
func (home *Home) showERD(database, tableSchema, tableName string) {
	if database == "" {
		return
	}
	if home.DBDriver.GetProvider() == drivers.DriverMySQL && tableName != "" {
		tableSchema = database
	}
	ctx, cancel := context.WithCancel(app.App.Context())
	text := tview.NewTextView().SetDynamicColors(false).SetScrollable(true).SetWrap(false)
	text.SetText("Loading relationship metadata…\nPress Esc to cancel.")
	page := tview.NewFlex().SetDirection(tview.FlexRow)
	page.SetBorder(true).SetTitle("ERD · " + database)
	page.AddItem(text, 0, 1, true)
	closeLoading := func() {
		cancel()
		mainPages.RemovePage(pageNameERDView)
		if home.Tree != nil {
			App.SetFocus(home.Tree)
		}
	}
	text.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape || event.Key() == tcell.KeyRune && event.Rune() == 'q' {
			closeLoading()
			return nil
		}
		return event
	})
	mainPages.AddPage(pageNameERDView, page, true, true)
	App.SetFocus(text)
	go func() {
		var schema erd.Schema
		var err error
		var graph erd.Graph
		if tableName != "" {
			schema, graph, err = home.loadERDGraph(ctx, database, erd.TableRef{Schema: tableSchema, Name: tableName}, app.App.ERDSettings().InitialDepth)
		} else {
			loader, ok := home.DBDriver.(erd.Loader)
			if !ok {
				err = fmt.Errorf("ERD metadata is not supported by this driver")
			} else {
				schema, err = loader.GetERDSchema(ctx, database)
			}
		}
		App.QueueUpdateDraw(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				cancel()
				mainPages.RemovePage(pageNameERDView)
				showERDMessage("Could not load ERD: "+err.Error(), func() {
					if home.Tree != nil {
						App.SetFocus(home.Tree)
					}
				})
				return
			}
			if tableName != "" {
				graphView := newERDGraphView(home, database, schema, graph, ctx, cancel)
				mainPages.AddPage(pageNameERDView, graphView.page, true, true)
				App.SetFocus(graphView.canvas)
				return
			}
			title := "ERD · " + schema.Database
			browser := newERDBrowser(schema, tableSchema, tableName)
			browser.SetTitle(title)
			browser.onClose = func() {
				cancel()
				if home.Tree != nil {
					App.SetFocus(home.Tree)
				}
			}
			mainPages.AddPage(pageNameERDView, browser, true, true)
			App.SetFocus(browser.list)
			cancel()
		})
	}()
}

func (home *Home) loadERDGraph(ctx context.Context, database string, root erd.TableRef, depth int) (erd.Schema, erd.Graph, error) {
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
		for _, ref := range frontier {
			if err := ctx.Err(); err != nil {
				return erd.Schema{}, erd.Graph{}, err
			}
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

func erdViewContent(schema erd.Schema, tableSchema, tableName string) (string, erd.Schema, error) {
	if tableName != "" {
		related, err := erd.ConnectedSchema(schema, tableSchema, tableName)
		if err != nil {
			return "", erd.Schema{}, err
		}
		schema = related
	}
	title := "ERD · " + schema.Database
	if tableName != "" {
		title += " · " + displayERDTableName(schema.Database, tableSchema, tableName)
	}
	return title, schema, nil
}

func newERDBrowser(schema erd.Schema, selectedSchema, selectedName string) *erdBrowser {
	tables := append([]erd.Table(nil), schema.Tables...)
	sort.Slice(tables, func(i, j int) bool {
		return tables[i].Schema+"\x00"+tables[i].Name < tables[j].Schema+"\x00"+tables[j].Name
	})
	list := tview.NewList().ShowSecondaryText(true).SetHighlightFullLine(true)
	list.SetBorder(true).SetTitle(fmt.Sprintf("Tables · %d", len(tables)))
	columns := tview.NewTextView().SetDynamicColors(false).SetScrollable(true).SetWrap(true)
	columns.SetBorder(true).SetTitle("Columns")
	relations := tview.NewTextView().SetDynamicColors(false).SetScrollable(true).SetWrap(true)
	relations.SetBorder(true).SetTitle("Relationships")
	right := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(columns, 0, 2, false).AddItem(relations, 0, 1, false)
	body := tview.NewFlex().SetDirection(tview.FlexColumn).AddItem(list, 0, 1, true).AddItem(right, 0, 3, false)
	footer := tview.NewTextView().SetText("j/k or ↑/↓: tables · Tab: panel · Esc/q: close").SetTextColor(app.Styles.SecondaryTextColor)
	page := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(body, 0, 1, true).AddItem(footer, 1, 0, false)
	page.SetBorder(true).SetTitle("ERD · " + schema.Database)
	browser := &erdBrowser{Flex: page, schema: schema, tables: tables, list: list, columns: columns, relations: relations, focusTargets: []tview.Primitive{list, columns, relations}}
	for _, table := range tables {
		links := 0
		for _, fk := range schema.ForeignKeys {
			if (fk.FromSchema == table.Schema && fk.FromTable == table.Name) || (fk.ToSchema == table.Schema && fk.ToTable == table.Name) {
				links++
			}
		}
		list.AddItem(displayERDTableName(schema.Database, table.Schema, table.Name), fmt.Sprintf("%d columns · %d foreign keys", len(table.Columns), links), 0, nil)
	}
	list.SetChangedFunc(func(index int, _ string, _ string, _ rune) { browser.update(index) })
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if browser.handleSharedInput(event) == nil {
			return nil
		}
		if event.Key() == tcell.KeyRune && (event.Rune() == 'j' || event.Rune() == 'k') && len(tables) > 0 {
			delta := 1
			if event.Rune() == 'k' {
				delta = -1
			}
			next := list.GetCurrentItem() + delta
			if next < 0 {
				next = 0
			}
			if next >= len(tables) {
				next = len(tables) - 1
			}
			list.SetCurrentItem(next)
			return nil
		}
		return event
	})
	for _, view := range []*tview.TextView{columns, relations} {
		currentView := view
		currentView.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			if browser.handleSharedInput(event) == nil {
				return nil
			}
			if event.Key() == tcell.KeyRune && (event.Rune() == 'j' || event.Rune() == 'k') {
				row, col := currentView.GetScrollOffset()
				if event.Rune() == 'j' {
					row++
				} else if row > 0 {
					row--
				}
				currentView.ScrollTo(row, col)
				return nil
			}
			return event
		})
	}
	initial := 0
	if selectedName != "" {
		for index, table := range tables {
			if table.Schema == selectedSchema && table.Name == selectedName {
				initial = index
				break
			}
		}
	}
	if len(tables) > 0 {
		list.SetCurrentItem(initial)
		browser.update(initial)
	} else {
		columns.SetText("No tables are visible in this database.")
		relations.SetText("No relationships")
	}
	browser.updateFocusBorders()
	return browser
}

func (browser *erdBrowser) handleSharedInput(event *tcell.EventKey) *tcell.EventKey {
	switch event.Key() {
	case tcell.KeyEscape:
		browser.close()
		return nil
	case tcell.KeyTab:
		browser.focusIndex = (browser.focusIndex + 1) % len(browser.focusTargets)
		browser.updateFocusBorders()
		App.SetFocus(browser.focusTargets[browser.focusIndex])
		return nil
	case tcell.KeyRune:
		if event.Rune() == 'q' {
			browser.close()
			return nil
		}
	}
	return event
}

func (browser *erdBrowser) close() {
	mainPages.RemovePage(pageNameERDView)
	if browser.onClose != nil {
		browser.onClose()
	}
}

func (browser *erdBrowser) updateFocusBorders() {
	for index, target := range browser.focusTargets {
		color := app.Styles.SecondaryTextColor
		if index == browser.focusIndex {
			color = app.Styles.PrimaryTextColor
		}
		switch primitive := target.(type) {
		case *tview.List:
			primitive.SetBorderColor(color)
		case *tview.TextView:
			primitive.SetBorderColor(color)
		}
	}
}

func (browser *erdBrowser) update(index int) {
	if index < 0 || index >= len(browser.tables) {
		return
	}
	table := browser.tables[index]
	name := displayERDTableName(browser.schema.Database, table.Schema, table.Name)
	browser.columns.SetTitle("Columns · " + name)
	browser.columns.SetText(formatERDEntity(browser.schema, table))
	browser.relations.SetTitle("Relationships · " + name)
	browser.relations.SetText(formatERDRelations(browser.schema, table))
	browser.relations.ScrollToBeginning()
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

func findERDTable(tables []erd.Table, schema, name string) erd.Table {
	for _, table := range tables {
		if table.Schema == schema && table.Name == name {
			return table
		}
	}
	return erd.Table{}
}

func showERDMessage(message string, onDone func()) {
	modal := tview.NewModal().SetText(message).AddButtons([]string{"OK"})
	modal.SetDoneFunc(func(_ int, _ string) {
		mainPages.RemovePage(pageNameERDView)
		if onDone != nil {
			onDone()
		}
	})
	mainPages.AddPage(pageNameERDView, modal, true, true)
	App.SetFocus(modal)
}
