package components

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/google/uuid"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/commands"
	"github.com/jorgerojas26/lazysql/drivers"
	"github.com/jorgerojas26/lazysql/helpers"
	"github.com/jorgerojas26/lazysql/helpers/logger"
	"github.com/jorgerojas26/lazysql/internal/history"
	"github.com/jorgerojas26/lazysql/internal/telemetry"
	"github.com/jorgerojas26/lazysql/lib"
	"github.com/jorgerojas26/lazysql/models"
)

type ResultsTableState struct {
	listOfDBChanges           *[]models.DBDMLChange
	error                     string
	currentSort               string
	databaseName              string
	tableName                 string
	primaryKeyColumnNames     []string
	columns                   [][]string
	constraints               [][]string
	foreignKeys               [][]string
	indexes                   [][]string
	records                   [][]string
	shownRecords              [][]string // The record in each row of the table, nil for a row that is not saved yet
	foreignKeyColumns         map[string]bool
	foreignKeyJumpTargets     map[string]foreignKeyJumpTarget
	rawCellValues             map[*tview.TableCell]string
	queryStatus               string
	lastEditorQuery           string
	lastEditorDatabase        string
	lastEditorQueryReplaySafe bool
	editorResultAvailable     bool
	markedRows                map[int]bool
	rangeAnchor               int
	rangeEnd                  int
	rangeCells                map[int][]rowCellPresentation
	isEditing                 bool
	isFiltering               bool
	isLoading                 bool
	showSidebar               bool
	loadingCancel             context.CancelFunc
	loadingMu                 sync.Mutex
	loadGeneration            uint64
	metadataStates            map[MetadataKind]MetadataState
	metadataErrors            map[MetadataKind]error
	metadataMu                sync.RWMutex
	referencingTables         [][]string
	referencingTablesError    error
}

// rowCellPresentation retains the full rendering state that SetBackgroundColor
// changes, including transparency (normal table cells inherit the table color).
type rowCellPresentation struct {
	style       tcell.Style
	background  tcell.Color
	transparent bool
}

type foreignKeyJumpTarget struct {
	ReferencedTable  string
	ReferencedColumn string
}

type editorQueryRun struct {
	database              string
	generation            uint64
	cancel                context.CancelFunc
	cancelRequested       bool
	started               time.Time
	firstUsefulResultOnce sync.Once
}

type csvExportRun struct {
	ctx        context.Context
	cancel     context.CancelFunc
	generation uint64
	finalPath  string

	mu           sync.Mutex
	rowsWritten  int
	wasCancelled bool
}

func (run *csvExportRun) setRowsWritten(rows int) {
	run.mu.Lock()
	if rows > run.rowsWritten {
		run.rowsWritten = rows
	}
	run.mu.Unlock()
}

func (run *csvExportRun) rows() int {
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.rowsWritten
}

func (run *csvExportRun) cancelAndGetRows() int {
	run.mu.Lock()
	run.wasCancelled = true
	rows := run.rowsWritten
	run.mu.Unlock()
	return rows
}

func (run *csvExportRun) canceled() bool {
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.wasCancelled
}

type ResultsTable struct {
	*tview.Table
	state                  *ResultsTableState
	Page                   *tview.Pages
	Wrapper                *tview.Flex
	Menu                   *ResultsTableMenu
	Filter                 *ResultsTableFilter
	Error                  *tview.Modal
	jsonViewer             *JSONViewer
	Pagination             *Pagination
	Editor                 *SQLEditor
	EditorPages            *tview.Pages
	ResultsInfo            *tview.TextView
	Tree                   *Tree
	Sidebar                *Sidebar
	SidebarContainer       *tview.Flex
	DBDriver               drivers.Driver
	Home                   *Home
	connectionIdentifier   string
	ConnectionURL          string
	ReadOnly               bool
	metadataCache          *metadataCache
	metadataCacheMu        sync.Mutex
	schemaLoader           *schemaLoader
	schemaLoaderMu         sync.Mutex
	editorSchemaMu         sync.RWMutex
	editorSchemaDatabase   string
	editorSchemaGeneration uint64
	editorSchemaTables     map[string]editorSchemaTable
	// Metadata consumers survive load generations but not table identity changes.
	metadataIdentityMu         sync.RWMutex
	metadataIdentityGeneration uint64
	// Structural metadata has its own identity-scoped lifetime. Records and
	// surface refreshes must not cancel it, while an identity transition does.
	metadataContext           context.Context
	metadataContextCancel     context.CancelFunc
	metadataContextGeneration uint64
	// Serialize identity transitions with metadata mutations after validation.
	metadataApplyMu sync.Mutex
	countMu         sync.Mutex
	countCancel     context.CancelFunc
	countGeneration uint64
	countKey        rowCountKey
	countKeySet     bool
	countAttempted  bool
	countManual     bool
	queryMu         sync.Mutex
	activeQuery     *editorQueryRun
	exportMu        sync.Mutex
	activeExport    *csvExportRun
	columnView      *visibleColumnContent
	aiSurface       *tview.Pages
}

func NewResultsTable(listOfDBChanges *[]models.DBDMLChange, tree *Tree, dbdriver drivers.Driver, home *Home, connectionIdentifier string, connectionURL string, readOnly bool) *ResultsTable {
	state := &ResultsTableState{
		records:               [][]string{},
		columns:               [][]string{},
		constraints:           [][]string{},
		foreignKeys:           [][]string{},
		indexes:               [][]string{},
		foreignKeyColumns:     map[string]bool{},
		foreignKeyJumpTargets: map[string]foreignKeyJumpTarget{},
		rawCellValues:         map[*tview.TableCell]string{},
		markedRows:            map[int]bool{},
		metadataStates:        newMetadataStates(),
		metadataErrors:        map[MetadataKind]error{},
		isEditing:             false,
		isLoading:             false,
		listOfDBChanges:       listOfDBChanges,
		showSidebar:           false,
	}

	wrapper := tview.NewFlex()
	wrapper.SetDirection(tview.FlexColumnCSS)

	errorModal := tview.NewModal()
	errorModal.AddButtons([]string{"Ok"})
	errorModal.SetText("An error occurred")
	errorModal.SetBackgroundColor(app.Styles.ErrorColor)
	errorModal.SetTextColor(app.Styles.PrimaryTextColor)
	errorModal.SetButtonStyle(tcell.StyleDefault.Foreground(app.Styles.PrimaryTextColor).Background(app.Styles.PrimitiveBackgroundColor))
	errorModal.SetFocus(0)

	pages := tview.NewPages()
	pages.AddPage(pageNameTable, wrapper, true, true)
	pages.AddPage(pageNameTableError, errorModal, true, false)

	pagination := NewPagination()

	sidebar := NewSidebar(dbdriver.GetProvider(), readOnly)

	table := &ResultsTable{
		Table:      tview.NewTable(),
		state:      state,
		Page:       pages,
		Wrapper:    wrapper,
		Error:      errorModal,
		Pagination: pagination,
		Editor:     nil,
		Tree:       tree,
		DBDriver:   dbdriver,
		Home:       home,
		Sidebar:    sidebar,
		// SidebarContainer is only used when AppConfig.SidebarOverlay is false.
		SidebarContainer:     tview.NewFlex(),
		connectionIdentifier: connectionIdentifier,
		ConnectionURL:        connectionURL,
		ReadOnly:             readOnly,
		metadataCache:        metadataCacheForHome(home),
	}

	table.initColumnVisibility()
	sidebar.RawCellValue = func(columnIndex int) string {
		row, _ := table.GetSelection()
		return table.getRawCellValue(row, columnIndex)
	}

	table.jsonViewer = NewJSONViewer(pages)

	// When AppConfig.SidebarOverlay is true, the sidebar is added as a page to the table.Page.
	// When AppConfig.SidebarOverlay is false, the sidebar is added to the table.SidebarContainer.
	table.Page.AddPage(pageNameSidebar, table.Sidebar, false, false)

	table.SetSelectable(true, true)
	table.SetBorders(true)
	table.SetFixed(1, 0)
	table.SetInputCapture(table.tableInputCapture)
	table.SetSelectedStyle(tcell.StyleDefault.Background(app.Styles.SecondaryTextColor).Foreground(tview.Styles.ContrastSecondaryTextColor))

	table.SetSelectionChangedFunc(func(row, _ int) {
		table.previewRowRange(row)
		if table.GetShowSidebar() {
			table.UpdateSidebar()
		}
	})

	go table.subscribeToTreeChanges(tree.Subscribe())
	go table.subscribeToSidebarChanges(sidebar.Subscribe())

	return table
}

func (table *ResultsTable) WithFilter() *ResultsTable {
	menu := NewResultsTableMenu()
	filter := NewResultsFilter()

	table.Menu = menu
	table.Filter = filter

	if App.Config().SidebarOverlay {
		table.Wrapper.AddItem(menu, 3, 0, false)
		table.Wrapper.AddItem(filter, 3, 0, false)
		table.Wrapper.AddItem(table, 0, 1, true)
		table.Wrapper.AddItem(table.Pagination, 3, 0, false)
	} else {
		tableContainer := tview.NewFlex().SetDirection(tview.FlexColumnCSS)
		tableContainer.AddItem(menu, 3, 0, false)
		tableContainer.AddItem(filter, 3, 0, false)
		tableContainer.AddItem(table, 0, 1, true)
		tableContainer.AddItem(table.Pagination, 3, 0, false)
		tableContainer.SetBorder(true)

		if table.ReadOnly {
			tableContainer.SetTitle(" [READ-ONLY] ")
			tableContainer.SetTitleColor(app.Styles.ReadOnlyColor)
		}

		table.SidebarContainer.AddItem(tableContainer, 0, 4, true)

		table.Wrapper.AddItem(table.SidebarContainer, 0, 1, true)
	}

	go table.subscribeToFilterChanges()

	return table
}

func (table *ResultsTable) WithEditor() *ResultsTable {
	editor := NewSQLEditor(table.ConnectionURL)
	editorPages := tview.NewPages()

	editor.SetFocusFunc(func() {
		table.SetIsEditing(true)
	})

	editor.SetBlurFunc(func() {
		table.SetIsEditing(false)
	})

	table.Editor = editor
	editor.SetQueryCancelFunc(table.CancelActiveQuery)
	editor.SetColumnCompletionLoader(table.requestEditorColumns)

	table.Wrapper.Clear()

	if app.App.AIConfig().Enabled {
		table.aiSurface = tview.NewPages()
		table.Wrapper.AddItem(editor, 12, 0, true)
	} else {
		table.Wrapper.AddItem(editor, 12, 0, true)
	}
	table.SetBorder(true)

	tableWrapper := tview.NewFlex().SetDirection(tview.FlexColumnCSS)
	tableWrapper.AddItem(table, 0, 1, false)
	tableWrapper.AddItem(table.Pagination, 3, 0, false)

	resultsInfoWrapper := tview.NewFlex().SetDirection(tview.FlexColumnCSS)
	resultsInfoText := tview.NewTextView()
	resultsInfoText.SetBorder(true)
	resultsInfoText.SetBorderColor(app.Styles.PrimaryTextColor)
	resultsInfoText.SetTextColor(app.Styles.PrimaryTextColor)
	resultsInfoWrapper.AddItem(resultsInfoText, 3, 0, false)

	editorPages.AddPage(pageNameTableEditorTable, tableWrapper, true, false)
	editorPages.AddPage(pageNameTableEditorResultsInfo, resultsInfoWrapper, true, true)

	table.EditorPages = editorPages
	table.ResultsInfo = resultsInfoText

	table.Wrapper.AddItem(editorPages, 0, 1, true)

	go table.subscribeToEditorChanges()

	return table
}

// loadEditorSchema publishes visible table names first, then lets the shared
// schema loader progressively enrich autocomplete with columns.
func (table *ResultsTable) loadEditorSchema() {
	ctx := app.App.Context()
	dbName := table.GetDatabaseName()
	if dbName == "" || table.DBDriver == nil {
		return
	}

	loader := table.schemaMetadataLoader()
	tablesMap, err := loader.loadTables(ctx, dbName)
	if err != nil {
		logger.Error("Failed to load tables for editor autocomplete", map[string]any{"error": err.Error()})
		return
	}

	schemas := []string(nil)
	if table.Tree != nil {
		schemas = table.Tree.Schemas
	}
	tableList := loader.visibleTables(dbName, tablesMap, schemas)
	generation := table.setEditorSchemaTables(dbName, tableList)
	allTables := editorTableNames(tableList)

	// This update is intentionally queued before any column work. The editor is
	// useful as soon as the table catalog is available, even for a large schema.
	app.App.QueueUpdateDraw(func() {
		if table.editorSchemaIsCurrent(dbName, generation) && table.Editor != nil {
			table.Editor.SetTables(allTables)
		}
	})

	go loader.preloadEditorColumns(ctx, dbName, tableList, schemaBulkLoadThreshold(), func(schemaTable editorSchemaTable, columnNames []string) {
		table.publishEditorColumns(dbName, generation, schemaTable, columnNames)
	})
}

func (table *ResultsTable) schemaMetadataLoader() *schemaLoader {
	if table.Home != nil && table.Home.schemaLoader != nil {
		return table.Home.schemaLoader
	}
	if table.Tree != nil && table.Tree.schemaLoader != nil {
		return table.Tree.schemaLoader
	}

	table.schemaLoaderMu.Lock()
	defer table.schemaLoaderMu.Unlock()
	if table.schemaLoader == nil {
		table.schemaLoader = newSchemaLoader(table.DBDriver, table.metadataCacheForTable())
	}
	return table.schemaLoader
}

func (table *ResultsTable) setEditorSchemaTables(database string, tables []editorSchemaTable) uint64 {
	table.editorSchemaMu.Lock()
	defer table.editorSchemaMu.Unlock()

	table.editorSchemaGeneration++
	table.editorSchemaDatabase = database
	table.editorSchemaTables = make(map[string]editorSchemaTable, len(tables)*2)
	bareCounts := make(map[string]int, len(tables))
	for _, schemaTable := range tables {
		bareCounts[strings.ToLower(schemaTable.bareName)]++
	}
	for _, schemaTable := range tables {
		table.editorSchemaTables[strings.ToLower(schemaTable.qualifiedName)] = schemaTable
		if bareCounts[strings.ToLower(schemaTable.bareName)] == 1 {
			table.editorSchemaTables[strings.ToLower(schemaTable.bareName)] = schemaTable
		}
	}
	return table.editorSchemaGeneration
}

func (table *ResultsTable) editorSchemaTableForHint(hint string) (editorSchemaTable, string, uint64, bool) {
	table.editorSchemaMu.RLock()
	defer table.editorSchemaMu.RUnlock()

	schemaTable, ok := table.editorSchemaTables[strings.ToLower(strings.TrimSpace(hint))]
	currentDatabase := ""
	if table.state != nil {
		currentDatabase = table.GetDatabaseName()
	}
	if !ok || (currentDatabase != "" && currentDatabase != table.editorSchemaDatabase) {
		return editorSchemaTable{}, "", table.editorSchemaGeneration, false
	}
	return schemaTable, table.editorSchemaDatabase, table.editorSchemaGeneration, true
}

func (table *ResultsTable) editorSchemaIsCurrent(database string, generation uint64) bool {
	table.editorSchemaMu.RLock()
	defer table.editorSchemaMu.RUnlock()
	if table.editorSchemaDatabase != database || table.editorSchemaGeneration != generation {
		return false
	}
	if table.state == nil {
		return true
	}
	currentDatabase := table.GetDatabaseName()
	return currentDatabase == "" || currentDatabase == database
}

func (table *ResultsTable) requestEditorColumns(hint string) {
	schemaTable, database, generation, ok := table.editorSchemaTableForHint(hint)
	if !ok || database == "" || table.DBDriver == nil {
		return
	}

	loader := table.schemaMetadataLoader()
	key, done := loader.requestColumns(app.App.Context(), database, schemaTable.qualifiedName)
	if done == nil {
		status, value, err := loader.cache.result(key)
		if err == nil && status == MetadataReady {
			// The completion callback runs on the editor's UI event loop. Apply
			// a ready cache hit directly rather than queueing onto that same loop.
			table.applyEditorColumns(database, generation, schemaTable, editorColumnNames(value))
		}
		return
	}

	go func() {
		<-done
		status, value, err := loader.cache.result(key)
		if err == nil && status == MetadataReady {
			table.publishEditorColumns(database, generation, schemaTable, editorColumnNames(value))
		}
	}()
}

func (table *ResultsTable) publishEditorColumns(database string, generation uint64, schemaTable editorSchemaTable, columnNames []string) {
	app.App.QueueUpdateDraw(func() {
		table.applyEditorColumns(database, generation, schemaTable, columnNames)
	})
}

func (table *ResultsTable) applyEditorColumns(database string, generation uint64, schemaTable editorSchemaTable, columnNames []string) {
	if !table.editorSchemaIsCurrent(database, generation) || table.Editor == nil {
		return
	}
	table.Editor.SetColumns(schemaTable.qualifiedName, columnNames)
	if schemaTable.qualifiedName == schemaTable.bareName || table.editorBareTableIsUnique(schemaTable) {
		table.Editor.SetColumns(schemaTable.bareName, columnNames)
	}
}

func (table *ResultsTable) editorBareTableIsUnique(schemaTable editorSchemaTable) bool {
	table.editorSchemaMu.RLock()
	defer table.editorSchemaMu.RUnlock()
	mapped, ok := table.editorSchemaTables[strings.ToLower(schemaTable.bareName)]
	return ok && mapped.qualifiedName == schemaTable.qualifiedName
}

func schemaBulkLoadThreshold() int {
	if App == nil || App.Config() == nil {
		return 0
	}
	return App.Config().SchemaBulkLoadThreshold
}

func (table *ResultsTable) subscribeToTreeChanges(ch <-chan models.StateChange) {
	for stateChange := range ch {
		// The records of a table stay in their database.
		if stateChange.Key == eventTreeSelectedDatabase && table.GetTableName() == "" {
			table.SetDatabaseName(stateChange.Value.(string))
		}
	}
}

func (table *ResultsTable) subscribeToSidebarChanges(ch <-chan models.StateChange) {
	for stateChange := range ch {
		switch stateChange.Key {
		case eventSidebarEditing:
			editing := stateChange.Value.(bool)
			table.SetIsEditing(editing)
		case eventSidebarUnfocusing:
			App.QueueUpdateDraw(func() {
				App.SetFocus(table)
			})
		case eventSidebarToggling:
			App.QueueUpdateDraw(func() {
				table.ShowSidebar(false)
			})
		case eventSidebarCommitEditing:
			params := stateChange.Value.(models.SidebarEditingCommitParams)

			App.QueueUpdateDraw(func() {
				table.SetInputCapture(table.tableInputCapture)
				table.SetIsEditing(false)

				row, err := table.Sidebar.editedRow()
				changedColumnIndex := table.GetColumnIndexByName(params.ColumnName)
				cellValue := models.CellValue{
					Type:             params.Type,
					Column:           params.ColumnName,
					Value:            params.NewValue,
					TableColumnIndex: changedColumnIndex,
					TableRowIndex:    row,
				}

				logger.Info("eventSidebarCommitEditing", map[string]any{"cellValue": cellValue, "params": params, "rowIndex": row, "changedColumnIndex": changedColumnIndex})
				if err == nil {
					err = table.AppendNewChange(models.DMLUpdateType, row, changedColumnIndex, cellValue)
				}
				if err != nil {
					table.UpdateSidebar()
					table.SetError(err.Error(), nil)
					return
				}
				table.GetCell(row, changedColumnIndex).SetText(tview.Escape(params.NewValue))
			})
		case eventSidebarError:
			errorMessage := stateChange.Value.(string)
			App.QueueUpdateDraw(func() {
				table.SetError(errorMessage, nil)
			})
		}
	}
}

func (table *ResultsTable) Clear() {
	table.state.rawCellValues = map[*tview.TableCell]string{}
	table.Table.Clear()
}

func (table *ResultsTable) RemoveRow(row int) {
	for column := 0; column < table.GetColumnCount(); column++ {
		delete(table.state.rawCellValues, table.GetCell(row, column))
	}
	table.Table.RemoveRow(row)
}

func (table *ResultsTable) AddRows(rows [][]string) {
	if table.state.rawCellValues == nil {
		table.state.rawCellValues = map[*tview.TableCell]string{}
	}

	for i, row := range rows {
		for j, cell := range row {
			tableCell := tview.NewTableCell(cell)
			if i > 0 {
				table.setCellDisplayValue(tableCell, j, cell)
			}
			tableCell.SetTextColor(app.Styles.PrimaryTextColor)

			if cell == "EMPTY&" || cell == "NULL&" || cell == "DEFAULT&" {
				if i == 0 {
					table.setCellDisplayValue(tableCell, j, cell)
				}
				tableCell.SetStyle(table.GetItalicStyle())
				tableCell.SetReference(cell)
			}

			tableCell.SetSelectable(i > 0)
			tableCell.SetExpansion(1)

			if i == 0 && table.shouldShowForeignKeyHeaderMarker(j) {
				tableCell.SetStyle(tcell.StyleDefault.Underline(true))
			}

			if i > 0 && table.shouldShowForeignKeyMarker(i, j, cell) {
				tableCell.SetStyle(tcell.StyleDefault.Underline(true))
			}

			table.SetCell(i, j, tableCell)
		}
	}
}

func (table *ResultsTable) AddInsertedRows() {
	row, col := table.GetSelection()
	rowIndex := table.GetRowCount()

	for _, insert := range *table.state.listOfDBChanges {
		if insert.Type != models.DMLInsertType || insert.Table != table.GetTableName() || insert.Database != table.GetDatabaseName() {
			continue
		}

		var reference any
		if len(insert.PrimaryKeyInfo) > 0 {
			reference = insert.PrimaryKeyInfo[0].Value
		}

		for j, cell := range insert.Values {
			tableCell := tview.NewTableCell("")
			table.setCellDisplayValue(tableCell, j, cell.Value.(string))
			tableCell.SetExpansion(1)
			tableCell.SetReference(reference)

			tableCell.SetTextColor(app.Styles.PrimaryTextColor)
			tableCell.SetBackgroundColor(app.Styles.TableInsertColor)

			table.SetCell(rowIndex, j, tableCell)
		}

		table.insertShownRecord(rowIndex)
		rowIndex++
	}
	table.Select(row, col)
}

func (table *ResultsTable) AppendNewRow(cells []models.CellValue, index int, UUID string) {
	for i, cell := range cells {
		tableCell := tview.NewTableCell("")
		table.setCellDisplayValue(tableCell, i, cell.Value.(string))
		tableCell.SetExpansion(1)
		// Appended rows have a reference to the row UUID so we can identify them later
		// Also, rows that have columns marked to be UPDATED will have a reference to the type of the new value (NULL, EMPTY, DEFAULT)
		// So, the cell reference will be used to determine if the row/column is an inserted row or if it's an UPDATED row
		// there might be a better way to do this, but it works for now
		tableCell.SetReference(UUID)
		tableCell.SetTextColor(app.Styles.PrimaryTextColor)
		tableCell.SetBackgroundColor(app.Styles.TableInsertColor)

		switch cell.Type {
		case models.Null, models.Empty, models.Default:
			tableCell.SetText(strings.Replace(cell.Value.(string), "&", "", 1))
			tableCell.SetStyle(table.GetItalicStyle())
			// tableCell.SetText("")

			tableCell.SetTextColor(app.Styles.InverseTextColor)
		}

		tableCell.SetBackgroundColor(app.Styles.TableInsertColor)
		table.SetCell(index, i, tableCell)
	}

	table.Select(index, 0)
	App.ForceDraw()
}

func (table *ResultsTable) tableInputCapture(event *tcell.EventKey) *tcell.EventKey {
	if event.Key() == tcell.KeyEscape && table.state.rangeAnchor != 0 {
		table.cancelRowRange()
		return nil
	}
	if event.Key() == tcell.KeyEscape && (table.CancelActiveQuery() || table.CancelExport()) {
		return nil
	}

	selectedRowIndex, selectedColumnIndex := table.GetSelection()
	colCount := table.GetColumnCount()
	rowCount := table.GetRowCount()

	eventKey := event.Rune()

	command := app.Keymaps.Group(app.TableGroup).Resolve(event)
	if command == commands.CancelQuery && (table.CancelActiveQuery() || table.CancelExport()) {
		return nil
	}

	if command == commands.ColumnVisibility {
		table.showColumnVisibility()
		return nil
	}

	menuCommands := []commands.Command{commands.RecordsMenu, commands.ColumnsMenu, commands.ConstraintsMenu, commands.ForeignKeysMenu, commands.IndexesMenu}

	if helpers.ContainsCommand(menuCommands, command) {
		table.Select(1, 0)
	}

	if table.Menu != nil {
		switch command {
		case commands.RecordsMenu:
			table.Menu.SetSelectedOption(1)
			table.SetRecords(table.GetRecords())
			table.AddInsertedRows()
			table.UpdateRowsColor(app.Styles.PrimaryTextColor, tview.Styles.PrimaryTextColor)
		case commands.ColumnsMenu:
			table.Menu.SetSelectedOption(2)
			table.showMetadataSurface(MetadataColumns)
		case commands.ConstraintsMenu:
			table.Menu.SetSelectedOption(3)
			table.showMetadataSurface(MetadataConstraints)
		case commands.ForeignKeysMenu:
			table.Menu.SetSelectedOption(4)
			table.showMetadataSurface(MetadataForeignKeys)
		case commands.IndexesMenu:
			table.Menu.SetSelectedOption(5)
			table.showMetadataSurface(MetadataIndexes)
		case commands.Refresh:
			table.RefreshActiveSurface()
		}
	}

	if command == commands.ExactCount {
		if table.Menu != nil && table.Menu.GetSelectedOption() == 1 {
			table.ToggleExactCount()
			return nil
		}
	}

	switch command {
	case commands.AppendNewRow:
		if table.ReadOnly {
			table.SetError("Cannot modify data: Connection is in read-only mode", nil)
			return nil
		}
		if table.Menu.GetSelectedOption() == 1 {
			table.appendNewRow()
		}
	case commands.DuplicateRow:
		if table.ReadOnly {
			table.SetError("Cannot modify data: Connection is in read-only mode", nil)
			return nil
		}
		if table.Menu.GetSelectedOption() == 1 {
			table.duplicateRow()
		}
	case commands.Search:
		table.search()
	}

	if rowCount == 1 || colCount == 0 {
		return nil
	}

	if command == commands.Edit {
		if table.ReadOnly {
			table.SetError("Cannot modify data: Connection is in read-only mode", nil)
			return nil
		}
		if table.Editor == nil {
			table.StartEditingCell(selectedRowIndex, selectedColumnIndex, func(_ string, _, _ int) {
				if table.GetShowSidebar() {
					table.UpdateSidebar()
				}
			})
		}
	} else if command == commands.GotoNext {
		if next := table.adjacentVisibleColumn(selectedColumnIndex, 1); next >= 0 {
			table.Select(selectedRowIndex, next)
		}
	} else if command == commands.GotoPrev {
		if previous := table.adjacentVisibleColumn(selectedColumnIndex, -1); previous >= 0 {
			table.Select(selectedRowIndex, previous)
		}
	} else if command == commands.GotoEnd {
		table.Select(selectedRowIndex, colCount-1)
	} else if command == commands.GotoStart {
		table.Select(selectedRowIndex, 0)
	} else if command == commands.GotoBottom {
		table.Select(rowCount-1, selectedColumnIndex)
	} else if command == commands.GotoTop {
		table.Select(1, selectedColumnIndex)
	} else if eventKey == 4 { // Ctrl + D
		if selectedRowIndex+7 > rowCount-1 {
			table.Select(rowCount-1, selectedColumnIndex)
		} else {
			table.Select(selectedRowIndex+7, selectedColumnIndex)
		}
	} else if eventKey == 21 { // Ctrl + U
		if selectedRowIndex-7 < 1 {
			table.Select(1, selectedColumnIndex)
		} else {
			table.Select(selectedRowIndex-7, selectedColumnIndex)
		}
	} else if command == commands.Delete {
		if table.ReadOnly {
			table.SetError("Cannot modify data: Connection is in read-only mode", nil)
			return nil
		}
		if table.Menu != nil && table.Menu.GetSelectedOption() == 1 && table.Editor == nil {

			isAnInsertedRow, indexOfInsertedRow := table.isAnInsertedRow(selectedRowIndex)

			if isAnInsertedRow {
				*table.state.listOfDBChanges = append((*table.state.listOfDBChanges)[:indexOfInsertedRow], (*table.state.listOfDBChanges)[indexOfInsertedRow+1:]...)
				table.RemoveRow(selectedRowIndex)
				if selectedRowIndex < len(table.state.shownRecords) {
					table.state.shownRecords = slices.Delete(table.state.shownRecords, selectedRowIndex, selectedRowIndex+1)
				}
				if selectedRowIndex-1 != 0 {
					table.Select(selectedRowIndex-1, 0)
				} else {
					if selectedRowIndex+1 < rowCount {
						table.Select(selectedRowIndex+1, 0)
					}
				}
			} else {
				err := table.AppendNewChange(models.DMLDeleteType, selectedRowIndex, -1, models.CellValue{TableColumnIndex: -1, TableRowIndex: selectedRowIndex, Column: table.GetColumnNameByIndex(selectedColumnIndex)})
				if err != nil {
					table.SetError(err.Error(), nil)
				}
			}

		}
	} else if command == commands.SetValue {
		if table.ReadOnly {
			table.SetError("Cannot modify data: Connection is in read-only mode", nil)
			return nil
		}
		if table.Editor == nil {
			table.SetIsEditing(true)
			table.SetInputCapture(nil)

			cell := table.GetCell(selectedRowIndex, selectedColumnIndex)
			x, y, _ := cell.GetLastPosition()

			list := NewSetValueList(table.DBDriver.GetProvider())
			findRow := table.trackRow(selectedRowIndex)

			list.OnFinish(func(selection models.CellValueType, value string) {
				table.FinishSettingValue()

				if selection >= 0 {
					row, err := findRow()
					if err == nil {
						err = table.AppendNewChange(models.DMLUpdateType, row, selectedColumnIndex, models.CellValue{Type: selection, Value: value, Column: table.GetColumnNameByIndex(selectedColumnIndex)})
					}
					if err != nil {
						table.SetError(err.Error(), nil)
					}
				}
			})

			list.Show(x, y, 30)
		}
	} else if command == commands.ToggleSidebar {
		if table.Editor == nil {
			table.ShowSidebar(!table.GetShowSidebar())
		}
	} else if command == commands.FocusSidebar {
		if table.GetShowSidebar() {
			App.SetFocus(table.Sidebar)
		}
	} else if command == commands.ShowRowJSONViewer {
		table.handleShowJSONViewer(commands.ShowRowJSONViewer)
		return nil
	} else if command == commands.ShowCellJSONViewer {
		table.handleShowJSONViewer(commands.ShowCellJSONViewer)
		return nil
	} else if command == commands.ForeignKeyJump || event.Key() == tcell.KeyEnter {
		if table.handleForeignKeyEnter(selectedRowIndex, selectedColumnIndex) {
			return nil
		}
		if event.Key() == tcell.KeyEnter && app.App.Config().EnterOpensJSONViewer {
			table.handleShowJSONViewer(commands.ShowCellJSONViewer)
			return nil
		}
	} else if command == commands.ReverseForeignKeyJump {
		table.handleReverseForeignKeyJump(selectedRowIndex)
		return nil
	} else if command == commands.RowRange {
		if table.state.rangeAnchor != 0 {
			table.cancelRowRange()
		} else if selectedRowIndex > 0 {
			table.state.rangeAnchor = selectedRowIndex
			table.previewRowRange(selectedRowIndex)
		}
		return nil
	} else if command == commands.RowSelect {
		if table.state.rangeAnchor != 0 {
			start, end := table.state.rangeAnchor, table.state.rangeEnd
			table.cancelRowRange()
			table.markRowRange(start, end)
		} else {
			table.toggleRowMark(selectedRowIndex)
		}
		return nil
	} else if command == commands.CopyRowsAs {
		table.showCopyRowsAs(selectedRowIndex)
		return nil
	} else if command == commands.Copy {
		clipboard := lib.NewClipboard()

		if err := clipboard.Write(table.copySelectionValue()); err != nil {
			table.SetError(err.Error(), nil)
		}
	} else if command == commands.OpenCellInExternalEditor {
		if table.ReadOnly {
			table.SetError("Cannot modify data: Connection is in read-only mode", nil)
			return nil
		}
		if table.Editor == nil && (runtime.GOOS == "linux" || runtime.GOOS == "darwin") {
			selectedCell := table.GetCell(selectedRowIndex, selectedColumnIndex)
			if selectedCell != nil {
				originalText := cellText(selectedCell)
				var newText string
				app.App.Suspend(func() {
					newText = openCellInExternalEditor(originalText)
				})
				// Strip trailing newline that editors typically add
				newText = strings.TrimSuffix(newText, "\n")
				if newText != originalText {
					columnName := table.GetColumnNameByIndex(selectedColumnIndex)
					err := table.AppendNewChange(models.DMLUpdateType, selectedRowIndex, selectedColumnIndex, models.CellValue{
						Type:             models.String,
						Value:            newText,
						Column:           columnName,
						TableColumnIndex: selectedColumnIndex,
						TableRowIndex:    selectedRowIndex,
					})
					if err != nil {
						selectedCell.SetText(tview.Escape(originalText))
						table.SetError(err.Error(), nil)
					}
					if table.GetShowSidebar() {
						table.UpdateSidebar()
					}
				}
			}
		}
		return nil
	} else if command == commands.ExportCSV {
		table.showCSVExportModal()
		return nil
	}

	if len(table.GetRecords()) > 0 {
		switch command {
		case commands.SortDesc:
			currentColumnName := table.GetColumnNameByIndex(selectedColumnIndex)
			table.Pagination.SetOffset(0)
			table.SetSortedBy(currentColumnName, "DESC")
		case commands.SortAsc:
			currentColumnName := table.GetColumnNameByIndex(selectedColumnIndex)
			table.Pagination.SetOffset(0)
			table.SetSortedBy(currentColumnName, "ASC")
		}
	}

	return event
}

func (table *ResultsTable) UpdateRows(rows [][]string) {
	table.showRows(rows, nil)
}

// showRows fills the table. records are the rows that can be edited, if any.
func (table *ResultsTable) showRows(rows, records [][]string) {
	table.state.shownRecords = slices.Clone(records)
	table.state.rawCellValues = map[*tview.TableCell]string{}
	table.clearRowMarks()
	table.Clear()
	table.AddRows(rows)
	table.refreshColumnVisibility()
	App.ForceDraw()
	table.Select(1, 0)
}

func (table *ResultsTable) UpdateRowsColor(headerColor tcell.Color, rowColor tcell.Color) {
	for i := 0; i < table.GetRowCount(); i++ {
		for j := 0; j < table.GetColumnCount(); j++ {
			cell := table.GetCell(i, j)
			if i == 0 && headerColor != 0 {
				if table.shouldShowForeignKeyHeaderMarker(j) {
					cell.SetStyle(tcell.StyleDefault.Underline(true))
					cell.SetTextColor(headerColor)
				} else {
					cell.SetStyle(tcell.StyleDefault)
					cell.SetTextColor(headerColor)
				}
			} else {
				cellReference := cell.GetReference()

				if cellReference != nil && (cellReference == "EMPTY&" || cellReference == "NULL&" || cellReference == "DEFAULT&") && (cell.BackgroundColor != app.Styles.TableDeleteColor && cell.BackgroundColor != app.Styles.TableChangeColor && cell.BackgroundColor != app.Styles.TableInsertColor) {
					cell.SetStyle(table.GetItalicStyle())
				} else if table.shouldShowForeignKeyMarker(i, j, cellText(cell)) {
					cell.SetStyle(tcell.StyleDefault.Underline(true))
					cell.SetTextColor(rowColor)
				} else {
					cell.SetStyle(tcell.StyleDefault)
					cell.SetTextColor(rowColor)
				}
			}
		}
	}
}

func (table *ResultsTable) shouldShowForeignKeyHeaderMarker(columnIndex int) bool {
	if table.Menu != nil && table.Menu.GetSelectedOption() != 1 {
		return false
	}

	if !table.IsForeignKeyJumpSupportedProvider() {
		return false
	}

	columnName := table.GetColumnNameByIndex(columnIndex)
	if columnName == "" || !table.isForeignKeyColumn(columnName) {
		return false
	}

	_, ok := table.getForeignKeyJumpTarget(columnName)
	return ok
}

func (table *ResultsTable) RemoveHighlightTable() {
	table.SetBorderColor(app.Styles.InverseTextColor)
	table.SetBordersColor(app.Styles.InverseTextColor)
	table.SetTitleColor(app.Styles.InverseTextColor)
	table.UpdateRowsColor(app.Styles.InverseTextColor, tview.Styles.InverseTextColor)
}

func (table *ResultsTable) RemoveHighlightAll() {
	table.RemoveHighlightTable()
	if table.Menu != nil {
		table.Menu.SetBlur()
	}
	if table.Filter != nil {
		table.Filter.RemoveHighlight()
	}
}

func (table *ResultsTable) HighlightTable() {
	table.SetBorderColor(app.Styles.PrimaryTextColor)
	table.SetBordersColor(app.Styles.PrimaryTextColor)
	table.SetTitleColor(app.Styles.PrimaryTextColor)
	table.UpdateRowsColor(app.Styles.PrimaryTextColor, tview.Styles.PrimaryTextColor)
}

func (table *ResultsTable) HighlightAll() {
	table.HighlightTable()
	if table.Menu != nil {
		table.Menu.SetFocus()
	}
	if table.Filter != nil {
		table.Filter.Highlight()
	}
}

func (table *ResultsTable) subscribeToFilterChanges() {
	ch := table.Filter.Subscribe()

	for stateChange := range ch {
		switch stateChange.Key {
		case eventResultsTableFiltering:
			if stateChange.Value != "" {
				table.FetchRecords(nil, func() {
					records := table.GetRecords()
					if len(records) > 0 {
						table.Menu.SetSelectedOption(1)
						table.SetIsFiltering(false)
						App.SetFocus(table)
						table.HighlightTable()
						table.Filter.HighlightLocal()
						table.SetInputCapture(table.tableInputCapture)
					}
				})
			} else {
				table.FetchRecords(nil, func() {
					table.SetIsFiltering(false)
					table.SetInputCapture(table.tableInputCapture)
					App.SetFocus(table)
					table.HighlightTable()
					table.Filter.HighlightLocal()
				})
			}
		}
	}
}

func (table *ResultsTable) subscribeToEditorChanges() {
	ch := table.Editor.Subscribe()

	for stateChange := range ch {
		switch stateChange.Key {
		case eventSQLEditorQuery:
			query := stateChange.Value.(string)
			if strings.TrimSpace(query) == "" {
				continue
			}
			usage.Feature(telemetry.QueryExecute)

			// Validate before starting a load or recording history. A CTE such as
			// "WITH ... INSERT" starts with "with" and must still be rejected on
			// a read-only connection before it reaches the driver.
			if table.ReadOnly {
				if err := drivers.ValidateQueryForReadOnly(query); err != nil {
					App.QueueUpdateDraw(func() {
						table.SetError("Cannot execute mutation query: Connection is in read-only mode", nil)
						table.SetLoading(false)
					})
					continue
				}
			}

			isSelect := queryReturnsRows(query, table.DBDriver.GetProvider())

			// Clear existing records immediately for SQL editor queries and start
			// a cancellable loading cycle on the UI goroutine. The active query is
			// registered in the same update so Escape cannot observe a gap between
			// loading and query state.
			var ctx context.Context
			var generation uint64
			var run *editorQueryRun
			App.QueueUpdateDraw(func() {
				ctx, generation = table.startLoad()
				table.state.lastEditorQuery = ""
				table.state.lastEditorQueryReplaySafe = false
				table.state.editorResultAvailable = false
				if isSelect {
					table.state.lastEditorQuery = query
					table.state.lastEditorDatabase = table.GetDatabaseName()
					table.state.lastEditorQueryReplaySafe = isReplaySafeQuery(query)
				}
				table.SetRecords([][]string{})
				table.Pagination.SetOffset(0)
				table.Pagination.ClearCount()
				table.Pagination.SetPageInfo(0, true)
				table.SetQueryStatus("Running query… [Esc cancel]")
				run = table.beginEditorQuery(generation)
			})

			if isSelect {
				go table.runEditorStreamQuery(ctx, run, query)
			} else {
				go table.runEditorDMLQuery(ctx, run, query)
			}

		case eventSQLEditorEscape:
			// The editor invokes CancelActiveQuery directly for an active query.
			// This event remains the normal focus/unfocus path when no query is
			// active.
			App.QueueUpdateDraw(func() {
				table.SetIsFiltering(false)
				App.SetFocus(table)
				table.HighlightTable()
				table.Editor.SetBlur()
				table.SetInputCapture(table.tableInputCapture)
			})
		}
	}
}

func leadingQueryVerb(query string) string {
	runes := []rune(query)
	for _, token := range tokenize(query) {
		if token.Type == TokenComment || token.Type == TokenWhitespace {
			continue
		}
		if token.Type == TokenKeyword || token.Type == TokenIdentifier {
			return strings.ToUpper(string(runes[token.Start:token.End]))
		}
		// Do not look beyond other syntax.
		return ""
	}
	return ""
}

// isSchemaMutatingQuery identifies the leading DDL verb independently of
// whether the statement is eligible for automatic export replay.
func isSchemaMutatingQuery(query string) bool {
	switch leadingQueryVerb(query) {
	case "ALTER", "COMMENT", "CREATE", "DROP", "GRANT", "RENAME", "REVOKE", "TRUNCATE":
		return true
	default:
		return false
	}
}

func (table *ResultsTable) beginEditorQuery(generation uint64) *editorQueryRun {
	run := &editorQueryRun{generation: generation, started: time.Now(), database: table.GetDatabaseName()}
	table.state.loadingMu.Lock()
	if table.state.loadGeneration == generation {
		run.cancel = table.state.loadingCancel
	}
	table.state.loadingMu.Unlock()

	table.queryMu.Lock()
	table.activeQuery = run
	table.queryMu.Unlock()
	return run
}

func (table *ResultsTable) invalidateEditorQuery() {
	table.queryMu.Lock()
	table.activeQuery = nil
	table.queryMu.Unlock()
}

func (table *ResultsTable) isCurrentEditorQuery(run *editorQueryRun) bool {
	if run == nil {
		return false
	}
	table.queryMu.Lock()
	defer table.queryMu.Unlock()
	return table.activeQuery == run
}

func (table *ResultsTable) finishEditorQuery(run *editorQueryRun) bool {
	if run == nil {
		return false
	}
	table.queryMu.Lock()
	if table.activeQuery != run {
		table.queryMu.Unlock()
		return false
	}
	table.activeQuery = nil
	table.queryMu.Unlock()

	table.state.loadingMu.Lock()
	if table.state.loadGeneration == run.generation {
		table.state.loadingCancel = nil
	}
	table.state.loadingMu.Unlock()
	return true
}

// IsQueryActive reports whether an interactive SQL result query is currently
// running. It is intentionally separate from the generic table loading state.
func (table *ResultsTable) IsQueryActive() bool {
	table.queryMu.Lock()
	defer table.queryMu.Unlock()
	return table.activeQuery != nil
}

// CancelActiveQuery cancels only an active SQL-editor result query. It returns
// false when Escape should retain its normal editor/table behavior.
func (table *ResultsTable) CancelActiveQuery() bool {
	table.queryMu.Lock()
	run := table.activeQuery
	if run == nil {
		table.queryMu.Unlock()
		return false
	}
	if run.cancelRequested {
		table.queryMu.Unlock()
		return true
	}
	run.cancelRequested = true
	// Stop accepting batches immediately. The stream's context is still
	// canceled below, while already rendered rows remain in the table.
	table.activeQuery = nil
	table.queryMu.Unlock()

	table.CancelExactCount()
	table.state.loadingMu.Lock()
	var cancel context.CancelFunc
	if table.state.loadGeneration == run.generation {
		cancel = table.state.loadingCancel
		table.state.loadingCancel = nil
		table.state.loadGeneration++
	}
	table.state.loadingMu.Unlock()
	if cancel != nil {
		cancel()
	}
	// The captured cancel is idempotent and protects against a load transition
	// racing with this cancellation request.
	if run.cancel != nil {
		run.cancel()
	}
	table.SetLoading(false)
	count := table.editorQueryRowCount()
	if count == 0 {
		table.SetQueryStatus("Query canceled")
	} else {
		table.SetQueryStatus(fmt.Sprintf("%d rows — partial result: query canceled", count))
	}
	return true
}

// CancelQuery is an alias for callers that use the shorter command-oriented
// name.
func (table *ResultsTable) CancelQuery() bool {
	return table.CancelActiveQuery()
}

func (table *ResultsTable) editorQueryRowCount() int {
	records := table.GetRecords()
	if len(records) == 0 {
		return 0
	}
	return len(records) - 1
}

func (table *ResultsTable) SetQueryStatus(status string) {
	table.state.queryStatus = status
	if table.Pagination != nil {
		table.Pagination.SetResultStatus(status)
	}
}

func (table *ResultsTable) GetQueryStatus() string {
	return table.state.queryStatus
}

func (table *ResultsTable) appendEditorQueryBatch(batch drivers.QueryBatch) {
	records := table.GetRecords()
	if len(records) == 0 && len(batch.Columns) > 0 {
		columns := append([]string(nil), batch.Columns...)
		records = append(records, columns)
	}
	if len(batch.Rows) > 0 {
		records = append(records, batch.Rows...)
	}
	if len(records) > 0 {
		table.SetRecords(records)
	}
}

func (table *ResultsTable) showEditorQueryResults() {
	table.SetIsFiltering(false)
	closeQuitConfirmation()
	table.HighlightTable()
	if table.Editor != nil {
		table.Editor.SetBlur()
	}
	table.SetInputCapture(table.tableInputCapture)
	if table.EditorPages != nil {
		table.EditorPages.SwitchToPage(pageNameTableEditorTable)
	}
	App.SetFocus(table)
}

func (table *ResultsTable) maxInteractiveQueryRows() int {
	config := App.Config()
	if config == nil {
		return models.DefaultMaxQueryRows
	}
	if config.MaxQueryRows < 0 {
		return models.DefaultMaxQueryRows
	}
	return config.MaxQueryRows
}

func (table *ResultsTable) renderEditorQueryBatch(ctx context.Context, run *editorQueryRun, batch drivers.QueryBatch) error {
	if ctx == nil || ctx.Err() != nil || !table.isCurrentEditorQuery(run) {
		return context.Canceled
	}

	applied := false
	App.QueueUpdateDraw(func() {
		if ctx.Err() != nil || !table.isCurrentEditorQuery(run) {
			return
		}
		firstPaint := len(table.GetRecords()) == 0
		table.appendEditorQueryBatch(batch)
		if len(batch.Columns) > 0 || len(batch.Rows) > 0 {
			table.state.editorResultAvailable = true
		}
		table.Pagination.SetPageInfo(table.editorQueryRowCount(), true)
		if firstPaint {
			table.showEditorQueryResults()
			run.firstUsefulResultOnce.Do(func() {
				logFirstUsefulResult("query_editor", run.started, map[string]any{
					"connection":          table.connectionIdentifier,
					"rows_in_first_batch": len(batch.Rows),
				})
			})
		}
		applied = true
	})
	if !applied {
		return context.Canceled
	}
	return nil
}

func (table *ResultsTable) streamEditorQuery(ctx context.Context, run *editorQueryRun, query string) (drivers.QueryStreamResult, error) {
	started := time.Now()
	onBatch := func(batch drivers.QueryBatch) error {
		return table.renderEditorQueryBatch(ctx, run, batch)
	}

	if streamer, ok := table.DBDriver.(drivers.QueryStreamer); ok {
		result, err := streamer.StreamQuery(ctx, run.database, query, table.maxInteractiveQueryRows(), onBatch)
		logDatabaseOperation(ctx, "stream_query", started, map[string]any{
			"connection": table.connectionIdentifier,
			"rows":       result.Rows,
			"truncated":  result.Truncated,
			"streaming":  true,
		}, err)
		return result, err
	}

	// Drivers without the optional streaming capability still use the final
	// context-aware query contract as a cancellable fallback.
	rows, count, err := table.DBDriver.ExecuteQuery(ctx, run.database, query)
	result := drivers.QueryStreamResult{Rows: count}
	if err != nil {
		logDatabaseOperation(ctx, "execute_query", started, map[string]any{
			"connection": table.connectionIdentifier,
			"rows":       result.Rows,
			"streaming":  false,
		}, err)
		return result, err
	}
	if len(rows) > 0 {
		result.Columns = append([]string(nil), rows[0]...)
		data := rows[1:]
		maxRows := table.maxInteractiveQueryRows()
		if maxRows > 0 && len(data) > maxRows {
			result.Truncated = true
			data = data[:maxRows]
		}
		result.Rows = len(data)
		if err := onBatch(drivers.QueryBatch{Columns: result.Columns, Rows: data}); err != nil {
			logDatabaseOperation(ctx, "execute_query", started, map[string]any{
				"connection": table.connectionIdentifier,
				"rows":       result.Rows,
				"truncated":  result.Truncated,
				"streaming":  false,
			}, err)
			return result, err
		}
	}
	logDatabaseOperation(ctx, "execute_query", started, map[string]any{
		"connection": table.connectionIdentifier,
		"rows":       result.Rows,
		"truncated":  result.Truncated,
		"streaming":  false,
	}, nil)
	return result, nil
}

func (table *ResultsTable) addEditorQueryToHistory(query string) {
	if err := history.AddQueryToHistory(table.connectionIdentifier, query); err != nil {
		logger.Error("Failed to add dispatched SQL-editor query to history", map[string]any{"error": err, "query": query, "connection": table.connectionIdentifier})
	}
}

func (table *ResultsTable) runEditorStreamQuery(ctx context.Context, run *editorQueryRun, query string) {
	if run != nil && run.cancel != nil {
		defer run.cancel()
	}
	if ctx == nil || ctx.Err() != nil || !table.isCurrentEditorQuery(run) {
		return
	}

	// The invocation below is the dispatch boundary. Recording immediately
	// before it captures completed, truncated, canceled, and post-dispatch
	// failed queries while validation failures never reach history.
	table.addEditorQueryToHistory(query)
	result, err := table.streamEditorQuery(ctx, run, query)
	if !table.isCurrentEditorQuery(run) {
		return
	}
	App.QueueUpdateDraw(func() {
		if !table.isCurrentEditorQuery(run) {
			return
		}

		table.finishEditorQuery(run)
		if len(table.GetRecords()) == 0 && len(result.Columns) > 0 {
			table.appendEditorQueryBatch(drivers.QueryBatch{Columns: result.Columns})
			table.state.editorResultAvailable = true
			run.firstUsefulResultOnce.Do(func() {
				logFirstUsefulResult("query_editor", run.started, map[string]any{
					"connection":          table.connectionIdentifier,
					"rows_in_first_batch": 0,
				})
			})
		}

		rowCount := table.editorQueryRowCount()
		canceled := errors.Is(err, context.Canceled) || ctx.Err() != nil
		if canceled {
			table.Pagination.SetPageInfo(rowCount, true)
			table.SetLoading(false)
			if rowCount == 0 {
				table.SetQueryStatus("Query canceled")
			} else {
				table.SetQueryStatus(fmt.Sprintf("%d rows — partial result: query canceled", rowCount))
			}
			if rowCount > 0 || len(result.Columns) > 0 {
				table.showEditorQueryResults()
			}
			return
		}

		if err != nil {
			table.SetLoading(false)
			if rowCount == 0 {
				table.SetQueryStatus(fmt.Sprintf("Query failed: %s", err.Error()))
				table.SetError(err.Error(), nil)
				return
			}
			table.Pagination.SetPageInfo(rowCount, true)
			table.SetQueryStatus(fmt.Sprintf("%d rows — partial result: %s", rowCount, err.Error()))
			table.showEditorQueryResults()
			return
		}

		table.Pagination.SetLimit(rowCount)
		if result.Truncated {
			table.Pagination.SetPageInfo(rowCount, true)
			table.SetQueryStatus(fmt.Sprintf("%d rows shown — result truncated (maximum %d)", rowCount, table.maxInteractiveQueryRows()))
		} else {
			table.Pagination.SetPageInfo(rowCount, false)
			table.SetQueryStatus("")
		}
		table.SetLoading(false)
		table.showEditorQueryResults()
	})
}

func (table *ResultsTable) runEditorDMLQuery(ctx context.Context, run *editorQueryRun, query string) {
	generation := run.generation
	if run.cancel != nil {
		defer run.cancel()
	}
	if ctx == nil || ctx.Err() != nil || !table.isCurrentLoad(ctx, generation) {
		return
	}

	table.addEditorQueryToHistory(query)
	result, err := table.DBDriver.ExecuteDMLStatement(ctx, run.database, query)
	ddl := isSchemaMutatingQuery(query)
	if err == nil && ddl {
		if table.Home != nil {
			database := run.database
			home := table.Home
			home.refreshSchemaAfterDDL(database)
		} else {
			// Standalone ResultsTable instances used by integrations still need
			// their connection-scoped metadata cache invalidated even though no
			// visible Home/tree is available to rebuild.
			table.metadataCacheForTable().invalidateAll()
		}
	}
	if ctx.Err() != nil {
		return
	}

	App.QueueUpdateDraw(func() {
		if !table.isCurrentLoad(ctx, generation) {
			return
		}

		table.finishEditorQuery(run)
		if err != nil {
			table.SetLoading(false)
			table.SetQueryStatus(fmt.Sprintf("Query failed: %s", err.Error()))
			table.SetError(err.Error(), nil)
			return
		}

		table.SetResultsInfo(result)
		table.SetQueryStatus("")
		table.SetLoading(false)
		// Clear filtering state before closing the quit confirmation: closing it
		// can synchronously trigger Home.focusTab, which re-focuses the editor
		// while filtering is still active.
		table.SetIsFiltering(false)
		closeQuitConfirmation()
		table.HighlightTable()
		table.Editor.SetBlur()
		table.SetInputCapture(table.tableInputCapture)
		table.EditorPages.SwitchToPage(pageNameTableEditorTable)
		App.SetFocus(table)

		// Arbitrary editor DML has no reliable table identity, so it must not
		// refresh whichever Records table happens to be open. Successful DDL
		// already started its cache invalidation/tree rebuild immediately after
		// the driver committed it, independent of this load generation.
	})
}

// Getters

func (table *ResultsTable) GetRecords() [][]string {
	return table.state.records
}

func (table *ResultsTable) GetIndexes() [][]string {
	return table.state.indexes
}

func (table *ResultsTable) GetColumns() [][]string {
	return table.state.columns
}

func (table *ResultsTable) GetConstraints() [][]string {
	return table.state.constraints
}

func (table *ResultsTable) GetForeignKeys() [][]string {
	return table.state.foreignKeys
}

func (table *ResultsTable) GetTableName() string {
	table.metadataIdentityMu.RLock()
	defer table.metadataIdentityMu.RUnlock()
	return table.state.tableName
}

func (table *ResultsTable) GetDatabaseName() string {
	table.metadataIdentityMu.RLock()
	defer table.metadataIdentityMu.RUnlock()
	return table.state.databaseName
}

func (table *ResultsTable) GetDatabaseAndTableName() string {
	return fmt.Sprintf("%s.%s", table.GetDatabaseName(), table.GetTableName())
}

func (table *ResultsTable) GetIsEditing() bool {
	return table.state.isEditing
}

func (table *ResultsTable) GetCurrentSort() string {
	return table.state.currentSort
}

func (table *ResultsTable) GetColumnNameByIndex(index int) string {
	columns := table.GetColumns()

	for i, col := range columns {
		if i > 0 && i == index+1 && len(col) > 0 {
			return col[0]
		}
	}

	records := table.GetRecords()
	if len(records) > 0 && index >= 0 && index < len(records[0]) {
		return records[0][index]
	}

	return ""
}

func (table *ResultsTable) GetColumnIndexByName(columnName string) int {
	records := table.GetRecords()
	if len(records) > 0 {
		for i, name := range records[0] {
			if name == columnName {
				return i
			}
		}
	}

	return -1
}

func (table *ResultsTable) GetIsLoading() bool {
	return table.state.isLoading
}

func (table *ResultsTable) GetIsFiltering() bool {
	return table.state.isFiltering
}

func (table *ResultsTable) GetShowSidebar() bool {
	return table.state.showSidebar
}

func (table *ResultsTable) GetPrimaryKeyColumnNames() []string {
	return table.state.primaryKeyColumnNames
}

// GetPrimaryKeySort returns an ORDER BY clause using primary key columns.
// Returns empty string if no primary key columns are available.
func (table *ResultsTable) GetPrimaryKeySort() string {
	pkColumnNames := table.GetPrimaryKeyColumnNames()
	if len(pkColumnNames) == 0 {
		return ""
	}
	// Use first primary key column for sorting
	return fmt.Sprintf("%s ASC", pkColumnNames[0])
}

// Setters

func (table *ResultsTable) SetRecords(rows [][]string) {
	table.state.records = rows
	if table.Editor != nil && len(rows) > 0 {
		table.state.editorResultAvailable = true
	}
	table.showRows(rows, rows)
	table.colorChangedCells()
}

func (table *ResultsTable) SetColumns(columns [][]string) {
	table.state.columns = columns
	if table.Table == nil || table.Editor != nil || (table.Menu != nil && table.Menu.GetSelectedOption() != 1) {
		return
	}
	for col := 0; col < table.GetColumnCount(); col++ {
		if !table.isBinaryColumn(col) {
			continue
		}
		for row := 1; row < table.GetRowCount(); row++ {
			cell := table.GetCell(row, col)
			if _, ok := table.state.rawCellValues[cell]; !ok {
				table.setCellDisplayValue(cell, col, table.getRawCellValue(row, col))
			}
		}
	}
}

func (table *ResultsTable) SetConstraints(constraints [][]string) {
	table.state.constraints = constraints
}

func (table *ResultsTable) SetForeignKeys(foreignKeys [][]string) {
	table.state.foreignKeys = foreignKeys
	table.rebuildForeignKeyJumpMetadata()
}

// SetReferencingTables stores the reverse foreign key lookup (see
// drivers.Driver.GetReferencingTables) for the currently loaded table.
func (table *ResultsTable) SetReferencingTables(referencingTables [][]string, err error) {
	table.state.referencingTables = referencingTables
	table.state.referencingTablesError = err
}

func (table *ResultsTable) SetIndexes(indexes [][]string) {
	table.state.indexes = indexes
}

func (table *ResultsTable) SetDatabaseName(databaseName string) {
	table.metadataApplyMu.Lock()
	table.metadataIdentityMu.Lock()
	if table.state.databaseName == databaseName {
		table.metadataIdentityMu.Unlock()
		table.metadataApplyMu.Unlock()
		return
	}
	table.state.databaseName = databaseName
	table.metadataIdentityGeneration++
	table.metadataIdentityMu.Unlock()
	table.cancelMetadataContextLocked()
	table.metadataApplyMu.Unlock()
	table.invalidateRowCount()
}

func (table *ResultsTable) SetTableName(tableName string) {
	table.metadataApplyMu.Lock()
	table.metadataIdentityMu.Lock()
	if table.state.tableName == tableName {
		table.metadataIdentityMu.Unlock()
		table.metadataApplyMu.Unlock()
		return
	}
	table.state.tableName = tableName
	table.metadataIdentityGeneration++
	table.metadataIdentityMu.Unlock()
	table.cancelMetadataContextLocked()
	table.metadataApplyMu.Unlock()
	table.invalidateRowCount()
}

func (table *ResultsTable) SetError(err string, done func()) {
	table.state.error = err

	table.Error.SetText(err)
	table.Error.SetDoneFunc(func(_ int, _ string) {
		table.state.error = ""
		table.Page.HidePage(pageNameTableError)
		closeQuitConfirmation()
		if table.GetIsFiltering() {
			if table.Editor != nil {
				App.SetFocus(table.Editor)
			} else {
				App.SetFocus(table.Filter.Input)
			}
		} else {
			App.SetFocus(table)
		}
		if done != nil {
			done()
		}
	})
	table.Page.ShowPage(pageNameTableError)
	App.SetFocus(table.Error)
	App.ForceDraw()
}

func (table *ResultsTable) SetResultsInfo(text string) {
	table.ResultsInfo.SetText(text)
}

func (table *ResultsTable) SetLoading(show bool) {
	table.state.isLoading = show
	table.Pagination.SetLoading(show)
}

func (table *ResultsTable) invalidateCSVExport() {
	table.exportMu.Lock()
	run := table.activeExport
	table.activeExport = nil
	table.exportMu.Unlock()

	if run != nil {
		run.cancelAndGetRows()
		if run.cancel != nil {
			run.cancel()
		}
	}
}

func (table *ResultsTable) beginCSVExport() *csvExportRun {
	// A full export has its own lifecycle; do not wait for or share an
	// interactive exact-count operation.
	table.CancelExactCount()
	ctx, generation := table.startLoad()
	run := &csvExportRun{ctx: ctx, cancel: func() {}, generation: generation}

	// startLoad owns the cancellation stored in ResultsTableState. Capture it
	// for a dedicated export cancellation path without exposing generic load
	// state to the CSV worker.
	table.state.loadingMu.Lock()
	if table.state.loadGeneration == generation && table.state.loadingCancel != nil {
		run.cancel = table.state.loadingCancel
	}
	table.state.loadingMu.Unlock()

	table.exportMu.Lock()
	table.activeExport = run
	table.exportMu.Unlock()
	if table.Pagination != nil {
		table.Pagination.ClearResultStatus()
	}
	return run
}

func (table *ResultsTable) isCurrentCSVExport(run *csvExportRun) bool {
	if run == nil || run.canceled() {
		return false
	}
	table.exportMu.Lock()
	defer table.exportMu.Unlock()
	return table.activeExport == run
}

func (table *ResultsTable) updateCSVExportProgress(run *csvExportRun, rows int) {
	if run == nil || !table.isCurrentCSVExport(run) {
		return
	}
	run.setRowsWritten(rows)
	App.QueueUpdateDraw(func() {
		if !table.isCurrentCSVExport(run) || table.Pagination == nil {
			return
		}
		table.Pagination.SetResultStatus(fmt.Sprintf("Exporting… %d rows written", run.rows()))
	})
}

// finishCSVExport applies the terminal state for an export. It must run on
// the UI goroutine so a canceled or superseded worker can never show a stale
// success modal.
func (table *ResultsTable) finishCSVExport(run *csvExportRun, exportErr error) bool {
	if run == nil {
		return false
	}

	table.exportMu.Lock()
	if table.activeExport != run {
		table.exportMu.Unlock()
		return false
	}
	table.activeExport = nil
	rows := run.rows()
	canceled := run.canceled() || run.ctx.Err() != nil || errors.Is(exportErr, context.Canceled)
	table.exportMu.Unlock()

	table.state.loadingMu.Lock()
	if table.state.loadGeneration == run.generation {
		table.state.loadingCancel = nil
	}
	table.state.loadingMu.Unlock()
	table.SetLoading(false)

	if canceled {
		if table.Pagination != nil {
			table.Pagination.SetResultStatus(fmt.Sprintf("Export canceled after %d rows written", rows))
		}
		return true
	}
	if exportErr != nil {
		if table.Pagination != nil {
			table.Pagination.ClearResultStatus()
		}
		table.SetError("Failed to export CSV: "+exportErr.Error(), nil)
		return true
	}

	if table.Pagination != nil {
		table.Pagination.ClearResultStatus()
	}
	table.showExportSuccessModal(run.finalPath, rows)
	return true
}

// CancelExport cancels the active CSV export, including the database context
// used by a full table or query export. It returns false when no export is
// running.
func (table *ResultsTable) CancelExport() bool {
	table.exportMu.Lock()
	run := table.activeExport
	if run == nil {
		table.exportMu.Unlock()
		return false
	}
	table.activeExport = nil
	rows := run.cancelAndGetRows()
	table.exportMu.Unlock()

	if run.cancel != nil {
		run.cancel()
	}
	table.state.loadingMu.Lock()
	if table.state.loadGeneration == run.generation {
		table.state.loadingCancel = nil
		table.state.loadGeneration++
	}
	table.state.loadingMu.Unlock()
	table.SetLoading(false)
	if table.Pagination != nil {
		table.Pagination.SetResultStatus(fmt.Sprintf("Export canceled after %d rows written", rows))
	}
	return true
}

// CancelActiveExport is the explicit alias used by callers that distinguish
// an export operation from ordinary table loading.
func (table *ResultsTable) CancelActiveExport() bool {
	return table.CancelExport()
}

func (table *ResultsTable) CancelLoading() bool {
	if table.CancelExport() {
		table.cancelMetadataContext()
		return true
	}

	table.CancelExactCount()

	table.state.loadingMu.Lock()
	cancel := table.state.loadingCancel
	table.state.loadingCancel = nil
	table.state.loadGeneration++
	table.state.loadingMu.Unlock()

	if cancel != nil {
		cancel()
		table.cancelMetadataContext()
		table.SetLoading(false)
		return true
	}
	return false
}

func (table *ResultsTable) startLoad() (context.Context, uint64) {
	// Any new operation supersedes an interactive result stream or export.
	// Clearing each consumer before canceling its context prevents late
	// batches from touching the new table state.
	table.invalidateCSVExport()
	table.invalidateEditorQuery()

	ctx, cancel := context.WithCancel(app.App.Context())

	table.state.loadingMu.Lock()
	previousCancel := table.state.loadingCancel
	table.state.loadingCancel = cancel
	table.state.loadGeneration++
	generation := table.state.loadGeneration
	table.state.loadingMu.Unlock()

	if previousCancel != nil {
		previousCancel()
	}

	table.SetLoading(true)
	table.SetQueryStatus("")
	return ctx, generation
}

func (table *ResultsTable) StartLoad() context.Context {
	ctx, _ := table.startLoad()
	return ctx
}

func (table *ResultsTable) isCurrentLoad(ctx context.Context, generation uint64) bool {
	if ctx == nil || ctx.Err() != nil {
		return false
	}

	table.state.loadingMu.Lock()
	defer table.state.loadingMu.Unlock()
	return table.state.loadGeneration == generation && table.state.loadingCancel != nil
}

func (table *ResultsTable) SetIsEditing(editing bool) {
	table.state.isEditing = editing
}

func (table *ResultsTable) SetIsFiltering(filtering bool) {
	table.state.isFiltering = filtering
}

func (table *ResultsTable) SetCurrentSort(sort string) {
	table.state.currentSort = sort
}

func (table *ResultsTable) SetSortedBy(column string, direction string) {
	sort := fmt.Sprintf("%s %s", column, direction)
	if table.GetCurrentSort() == sort {
		return
	}

	previousRow, previousColumn := table.GetSelection()
	table.fetchRecords(sort, nil, func() {
		table.SetCurrentSort(sort)
		table.Select(previousRow, previousColumn)
		table.updateSortHeader(column, direction)
		App.ForceDraw()
	})
}

func (table *ResultsTable) SetPrimaryKeyColumnNames(primaryKeyColumnNames []string) {
	table.state.primaryKeyColumnNames = primaryKeyColumnNames
}

func (table *ResultsTable) FetchRecords(onError func(), onSuccess func()) {
	table.fetchRecords(table.GetCurrentSort(), onError, onSuccess)
}

// FetchRecordsPage runs the production Records page orchestration without
// requiring a ResultsTable UI. It preserves the driver's lookahead contract
// while returning only the rows that belong on the visible page.
func FetchRecordsPage(
	ctx context.Context,
	driver drivers.Driver,
	database, table, where, sort string,
	offset, limit int,
) (drivers.PageResult, [][]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if driver == nil {
		return drivers.PageResult{}, nil, errors.New("database driver is nil")
	}

	page, err := driver.GetRecords(ctx, database, table, where, sort, offset, limit)
	if err != nil {
		return page, nil, err
	}
	return page, trimRecordsToPage(page.Rows, limit), nil
}

func (table *ResultsTable) fetchRecords(sort string, onError func(), onSuccess func(), metadataToLoad ...MetadataKind) {
	databaseName := table.GetDatabaseName()
	tableName := table.GetTableName()
	where := ""
	if table.Filter != nil {
		where = table.Filter.GetCurrentFilter()
	}
	countKey := rowCountKey{database: databaseName, table: tableName, where: where}
	table.prepareRowCountIdentity(countKey)
	offset := table.Pagination.GetOffset()
	pageSize := table.Pagination.GetLimit()
	ctx, generation := table.startLoad()
	started := time.Now()

	go func() {
		if !table.isCurrentLoad(ctx, generation) {
			return
		}

		page, visibleRows, err := FetchRecordsPage(ctx, table.DBDriver, databaseName, tableName, where, sort, offset, pageSize)
		logDatabaseOperation(ctx, "fetch_records", started, map[string]any{
			"database": databaseName,
			"table":    tableName,
			"offset":   offset,
			"limit":    pageSize,
			"rows":     max(len(page.Rows)-1, 0),
		}, err)
		if !table.isCurrentLoad(ctx, generation) {
			return
		}

		if err != nil {
			App.QueueUpdateDraw(func() {
				if !table.isCurrentLoad(ctx, generation) {
					return
				}
				table.SetError(err.Error(), onError)
				table.SetLoading(false)
			})
			return
		}

		App.QueueUpdateDraw(func() {
			if !table.isCurrentLoad(ctx, generation) {
				return
			}

			if where != "" && page.Query != "" {
				if err := history.AddQueryToHistory(table.connectionIdentifier, page.Query); err != nil {
					logger.Error("Failed to add filter query to history", map[string]any{"error": err, "query": page.Query, "connection": table.connectionIdentifier})
				}
			}

			table.SetRecords(visibleRows)
			table.Select(1, 0)
			table.Pagination.SetPageInfo(max(len(visibleRows)-1, 0), page.HasNextPage)
			table.SetLoading(false)
			logFirstUsefulResult("records", started, map[string]any{
				"database": databaseName,
				"table":    tableName,
				"rows":     max(len(visibleRows)-1, 0),
			})

			if onSuccess != nil {
				onSuccess()
			}
			if table.Menu != nil {
				table.startAutomaticRowCount(countKey)
			}
		})

		// QueueUpdateDraw returns only after the page has been rendered, so
		// structural metadata and row counts cannot delay the first useful
		// Records paint.
		go table.loadRecordsMetadata(ctx, generation, databaseName, tableName, metadataToLoad...)
	}()
}

func trimRecordsToPage(rows [][]string, pageSize int) [][]string {
	if pageSize <= 0 {
		pageSize = drivers.DefaultRowLimit
	}
	if len(rows) <= 1 || len(rows)-1 <= pageSize {
		return rows
	}

	visibleRows := make([][]string, 0, pageSize+1)
	visibleRows = append(visibleRows, rows[0])
	visibleRows = append(visibleRows, rows[1:pageSize+1]...)
	return visibleRows
}

func (table *ResultsTable) updateSortHeader(column, direction string) {
	var columnNames []string
	columns := table.GetColumns()
	for i := 1; i < len(columns); i++ {
		if len(columns[i]) > 0 {
			columnNames = append(columnNames, columns[i][0])
		}
	}

	if len(columnNames) == 0 {
		records := table.GetRecords()
		if len(records) > 0 {
			columnNames = records[0]
		}
	}

	iconDirection := "▲"
	if direction == "DESC" {
		iconDirection = "▼"
	}

	for i, columnName := range columnNames {
		tableCell := tview.NewTableCell(columnName)
		tableCell.SetSelectable(false)
		tableCell.SetExpansion(1)
		tableCell.SetTextColor(app.Styles.PrimaryTextColor)
		// Keep the undecorated name so readers never pick up the sort icon.
		tableCell.SetReference(columnName)
		if columnName == column {
			tableCell.SetText(fmt.Sprintf("%s %s", columnName, iconDirection))
		}
		table.SetCell(0, i, tableCell)
	}
}

func (table *ResultsTable) loadRecordsMetadata(ctx context.Context, generation uint64, databaseName, tableName string, kinds ...MetadataKind) {
	if !table.isCurrentLoad(ctx, generation) {
		return
	}
	if len(kinds) == 0 {
		kinds = metadataKinds
	}

	// Records refreshes pass only PrimaryKeys here. A valid local PK result is
	// already sufficient, while an unloaded/failed result may be retried.
	if len(kinds) == 1 && kinds[0] == MetadataPrimaryKeys && table.GetMetadataState(MetadataPrimaryKeys) == MetadataReady {
		return
	}

	// Each requested metadata kind has its own cache entry and worker. Starting
	// them without waiting preserves Records as the only operation on the
	// critical path and allows independent metadata calls to overlap.
	for _, kind := range kinds {
		table.loadMetadataKind(ctx, generation, databaseName, tableName, kind)
	}
}

func (table *ResultsTable) updateMetadataRows(menuOption int, rows [][]string) {
	if table.Menu != nil && table.Menu.GetSelectedOption() == menuOption {
		table.UpdateRows(rows)
	}
}

func (table *ResultsTable) StartEditingCell(row int, col int, callback func(newValue string, row, col int)) {
	table.SetIsEditing(true)
	table.SetInputCapture(nil)

	cell := table.GetCell(row, col)
	inputField := tview.NewInputField()
	inputField.SetText(cellText(cell))
	inputField.SetFieldBackgroundColor(app.Styles.PrimaryTextColor)
	inputField.SetFieldTextColor(app.Styles.PrimitiveBackgroundColor)
	inputField.SetBorder(true)

	findRow := table.trackRow(row)

	inputField.SetDoneFunc(func(key tcell.Key) {
		table.SetIsEditing(false)
		currentValue := cellText(cell)
		newValue := inputField.GetText()
		columnName := table.columnHeaderName(col)

		var appendErr error

		if key != tcell.KeyEscape {
			if currentValue != newValue {
				if _, appendErr = findRow(); appendErr == nil {
					appendErr = table.AppendNewChange(models.DMLUpdateType, row, col, models.CellValue{Type: models.String, Value: newValue, Column: columnName, TableColumnIndex: col, TableRowIndex: row})
				}
				if appendErr == nil {
					table.GetCell(row, col).SetText(tview.Escape(newValue))
				} else {
					key = tcell.KeyEnter // Stay on the cell and show the error
				}
			}

			switch key {
			case tcell.KeyTab:
				nextEditableColumnIndex := table.adjacentVisibleColumn(col, 1)

				if nextEditableColumnIndex >= 0 {
					table.Select(row, nextEditableColumnIndex)

					table.StartEditingCell(row, nextEditableColumnIndex, callback)

				}
			case tcell.KeyBacktab:
				nextEditableColumnIndex := table.adjacentVisibleColumn(col, -1)

				if nextEditableColumnIndex >= 0 {
					table.Select(row, nextEditableColumnIndex)

					table.StartEditingCell(row, nextEditableColumnIndex, callback)

				}
			}

		}

		if key == tcell.KeyEnter || key == tcell.KeyEscape {
			table.SetInputCapture(table.tableInputCapture)
			table.Page.RemovePage(pageNameTableEditCell)

			if appendErr != nil {
				table.SetError(appendErr.Error(), nil)
			} else {
				App.SetFocus(table)
			}
		}

		if callback != nil {
			callback(newValue, row, col)
		}
	})

	x, y, width := cell.GetLastPosition()
	inputField.SetRect(x-1, y-1, width+3, 3)
	table.Page.AddPage(pageNameTableEditCell, inputField, false, true)
	App.SetFocus(inputField)
}

func (table *ResultsTable) handleShowJSONViewer(command commands.Command) {
	selectedRow, selectedCol := table.GetSelection()
	if selectedRow == 0 { // It's the header
		return
	}

	// is an inserted row, do not show json viewer
	isAnInsertedRow, _ := table.isAnInsertedRow(selectedRow)
	if isAnInsertedRow {
		return
	}

	rowData := make(map[string]string)

	switch command {
	case commands.ShowRowJSONViewer:
		for i := 0; i < table.GetColumnCount(); i++ {
			columnName := table.GetColumnNameByIndex(i)
			cellValue := cellText(table.GetCell(selectedRow, i))
			rowData[columnName] = cellValue
		}
	case commands.ShowCellJSONViewer:
		columnName := table.GetColumnNameByIndex(selectedCol)
		cellValue := cellText(table.GetCell(selectedRow, selectedCol))
		rowData[columnName] = cellValue
	}

	table.jsonViewer.Show(rowData, table)
}

func (table *ResultsTable) CheckIfRowIsInserted(rowID string) bool {
	for _, dmlChange := range *table.state.listOfDBChanges {
		if dmlChange.Type == models.DMLInsertType && dmlChange.PrimaryKeyInfo[0].Value == rowID {
			return true
		}
	}

	return false
}

func (table *ResultsTable) MutateInsertedRowCell(index int, newValue models.CellValue) error {
	changes := slices.Clone(*table.state.listOfDBChanges)
	values := slices.Clone(changes[index].Values)
	if i := valueIndex(changes[index], newValue.Column); i >= 0 {
		values[i] = newValue
	}
	changes[index].Values = values

	if err := checkLaterChanges(changes, index); err != nil {
		return err
	}

	*table.state.listOfDBChanges = changes

	return nil
}

func (table *ResultsTable) AppendNewChange(changeType models.DMLType, rowIndex int, colIndex int, value models.CellValue) error {
	tableCell := table.GetCell(rowIndex, colIndex)

	if isAnInsertedRow, index := table.isAnInsertedRow(rowIndex); isAnInsertedRow {
		if changeType == models.DMLUpdateType {
			value = table.applyCellEdit(rowIndex, colIndex, value)
		}
		if err := table.MutateInsertedRowCell(index, value); err != nil {
			return err
		}
		if changeType == models.DMLUpdateType {
			switch value.Type {
			case models.Null, models.Empty, models.Default:
				tableCell.SetText(value.Value.(string))
				tableCell.SetStyle(tcell.StyleDefault.Italic(true))
			}
		}
		return nil
	}

	if table.Menu != nil && table.GetTableName() != "" && table.Menu.GetSelectedOption() != 1 {
		return errors.New("records can only be edited in the Records tab")
	}

	key, err := table.primaryKeyValue(rowIndex)
	if err != nil {
		return err
	}
	if len(key) == 0 {
		return fmt.Errorf("no key columns found for row %d", rowIndex)
	}
	change := models.DBDMLChange{
		Database:       table.GetDatabaseName(),
		Table:          table.GetTableName(),
		PrimaryKeyInfo: key,
	}

	originalValue := ""
	if changeType == models.DMLUpdateType {
		record := table.state.shownRecords[rowIndex]
		if colIndex < 0 || colIndex >= len(record) {
			return fmt.Errorf("column %q not found", value.Column)
		}
		originalValue = record[colIndex]
		value = table.applyCellEdit(rowIndex, colIndex, value)
		value.Column = table.state.shownRecords[0][colIndex]
	}

	change.Type = changeType
	change.Values = []models.CellValue{value}
	changes, err := addPendingChange(*table.state.listOfDBChanges, change, originalValue)
	if err != nil {
		return err
	}

	if len(changes) > len(*table.state.listOfDBChanges) {
		switch changeType {
		case models.DMLUpdateType:
			usage.Feature(telemetry.RowUpdate)
		case models.DMLDeleteType:
			usage.Feature(telemetry.RowDelete)
		}
	}
	*table.state.listOfDBChanges = changes

	if changeType == models.DMLUpdateType {
		tableCell.SetStyle(tcell.StyleDefault)

		switch value.Type {
		case models.Null, models.Empty, models.Default:
			tableCell.SetText(value.Value.(string))
			tableCell.SetReference(value.Value.(string) + "&")
		}
	}

	// Without a primary key, equal rows change together.
	for row := 1; row < len(table.state.shownRecords); row++ {
		if !rowHasKey(table.changeOfRow(row), change, false) {
			continue
		}
		if changeType == models.DMLDeleteType {
			table.SetRowColor(row, app.Styles.PrimitiveBackgroundColor)
		} else {
			table.SetCellColor(row, colIndex, app.Styles.PrimitiveBackgroundColor)
		}
		table.colorChangedRow(row)
	}

	return nil
}

// changeOfRow returns a change that looks for the record that the row shows.
func (table *ResultsTable) changeOfRow(rowIndex int) models.DBDMLChange {
	return models.DBDMLChange{
		Database:       table.GetDatabaseName(),
		Table:          table.GetTableName(),
		PrimaryKeyInfo: table.GetPrimaryKeyValue(rowIndex),
	}
}

// trackRow remembers a row that is going to be edited. The returned function
// gives its index, or an error if the rows were loaded again in the meantime
// and another row took its place.
func (table *ResultsTable) trackRow(rowIndex int) func() (int, error) {
	cell := table.GetCell(rowIndex, 0)
	key := table.GetPrimaryKeyValue(rowIndex)

	return func() (int, error) {
		if table.GetCell(rowIndex, 0) == cell || len(key) > 0 && slices.Equal(key, table.GetPrimaryKeyValue(rowIndex)) {
			return rowIndex, nil
		}
		return 0, errors.New("the rows were loaded again, please repeat the change")
	}
}

func (table *ResultsTable) GetPrimaryKeyValue(rowIndex int) []models.PrimaryKeyInfo {
	info, err := table.primaryKeyValue(rowIndex)
	if err != nil {
		return nil
	}
	return info
}

func (table *ResultsTable) primaryKeyValue(rowIndex int) ([]models.PrimaryKeyInfo, error) {
	shown := table.state.shownRecords
	if len(shown) == 0 {
		if table.GetIsLoading() {
			return nil, errors.New("the rows are loading, wait for them to arrive")
		}
		if shown == nil {
			return nil, errors.New("the rows are not loaded, press R to reload them")
		}
		return nil, errors.New("the rows were loaded again, please repeat the change")
	}
	if rowIndex <= 0 || rowIndex >= len(shown) || shown[rowIndex] == nil {
		return nil, errors.New("the rows were loaded again, please repeat the change")
	}

	record := shown[rowIndex]
	columnNames := table.GetPrimaryKeyColumnNames()
	if len(columnNames) == 0 {
		columnNames = shown[0]
	}

	info := []models.PrimaryKeyInfo{}

	for _, columnName := range columnNames {
		columnIndex := table.GetColumnIndexByName(columnName)
		if columnIndex < 0 || columnIndex >= len(record) {
			return nil, fmt.Errorf("the key column %q is not in the table", columnName)
		}
		switch record[columnIndex] {
		case "NULL&", "EMPTY&":
			return nil, fmt.Errorf("row %d has no value in the key column %q", rowIndex, columnName)
		}
		info = append(info, models.PrimaryKeyInfo{Name: columnName, Value: record[columnIndex]})
	}

	return info, nil
}

func (table *ResultsTable) SetRowColor(rowIndex int, color tcell.Color) {
	for i := 0; i < table.GetColumnCount(); i++ {
		table.GetCell(rowIndex, i).SetBackgroundColor(color)
	}
}

func (table *ResultsTable) SetCellColor(rowIndex int, colIndex int, color tcell.Color) {
	table.GetCell(rowIndex, colIndex).SetBackgroundColor(color)
}

// toggleRowMark adds or removes a row from the selection used by Copy.
// The header row (index 0) can never be marked.
func (table *ResultsTable) toggleRowMark(rowIndex int) {
	if rowIndex <= 0 || rowIndex >= table.GetRowCount() {
		return
	}

	if table.state.markedRows == nil {
		table.state.markedRows = map[int]bool{}
	}

	if table.state.markedRows[rowIndex] {
		delete(table.state.markedRows, rowIndex)
		table.SetRowColor(rowIndex, app.Styles.PrimitiveBackgroundColor)
		// Restore any change/delete highlighting the row had before it was marked.
		table.colorChangedCells()
	} else {
		table.state.markedRows[rowIndex] = true
		table.SetRowColor(rowIndex, app.Styles.TableMarkedColor)
	}
}

// markRowRange adds both endpoints and every row between them without removing
// marks outside the range.
func (table *ResultsTable) markRowRange(start, end int) {
	if start > end {
		start, end = end, start
	}
	for row := max(start, 1); row <= end && row < table.GetRowCount(); row++ {
		if !table.state.markedRows[row] {
			table.toggleRowMark(row)
		}
	}
}

// previewRowRange highlights the inclusive visual range without changing the
// individually marked rows. Remember original styles and transparency so Esc
// restores normal, updated, deleted and inserted cells exactly.
func (table *ResultsTable) previewRowRange(end int) {
	if table.state.rangeAnchor == 0 || end <= 0 || end >= table.GetRowCount() {
		return
	}
	table.restoreRowRangeCells()
	table.state.rangeEnd = end
	table.state.rangeCells = map[int][]rowCellPresentation{}
	start := table.state.rangeAnchor
	if start > end {
		start, end = end, start
	}
	for row := start; row <= end; row++ {
		original := make([]rowCellPresentation, table.GetColumnCount())
		for col := range original {
			cell := table.GetCell(row, col)
			original[col] = rowCellPresentation{cell.Style, cell.BackgroundColor, cell.Transparent}
		}
		table.state.rangeCells[row] = original
		table.SetRowColor(row, app.Styles.TableMarkedColor)
	}
}

func (table *ResultsTable) restoreRowRangeCells() {
	for row, originals := range table.state.rangeCells {
		for col, original := range originals {
			if cell := table.GetCell(row, col); cell != nil {
				cell.Style = original.style
				cell.BackgroundColor = original.background
				cell.Transparent = original.transparent
			}
		}
	}
	table.state.rangeCells = nil
}

func (table *ResultsTable) cancelRowRange() {
	table.restoreRowRangeCells()
	table.state.rangeAnchor = 0
	table.state.rangeEnd = 0
}

// clearRowMarks drops every marked row and visual range on rebuild.
func (table *ResultsTable) clearRowMarks() {
	table.cancelRowRange()
	table.state.markedRows = map[int]bool{}
}

// GetMarkedRowIndexes returns the marked row indexes ordered from top to bottom.
func (table *ResultsTable) GetMarkedRowIndexes() []int {
	indexes := make([]int, 0, len(table.state.markedRows))
	for rowIndex := range table.state.markedRows {
		indexes = append(indexes, rowIndex)
	}
	slices.Sort(indexes)
	return indexes
}

// markedRowsToText renders the marked rows as tab separated values, one row
// per line, ordered from top to bottom. Out of range indexes are skipped so a
// stale mark can never cause a panic.
func (table *ResultsTable) markedRowsToText() string {
	columnCount := table.GetColumnCount()
	rowCount := table.GetRowCount()

	var builder strings.Builder
	wroteRow := false

	for _, rowIndex := range table.GetMarkedRowIndexes() {
		if rowIndex <= 0 || rowIndex >= rowCount {
			continue
		}

		if wroteRow {
			_ = builder.WriteByte('\n')
		}

		for columnIndex := 0; columnIndex < columnCount; columnIndex++ {
			if columnIndex > 0 {
				_ = builder.WriteByte('\t')
			}
			_, _ = builder.WriteString(table.getRawCellValue(rowIndex, columnIndex))
		}

		wroteRow = true
	}

	return builder.String()
}

func (table *ResultsTable) appendNewRow() {
	dbColumns := table.GetColumns()
	newRowTableIndex := table.GetRowCount()
	newRowUUID := uuid.New().String()
	newRow := make([]models.CellValue, len(dbColumns)-1)

	for i, column := range dbColumns {
		if i != 0 { // Skip the first row because they are the column names (e.x "Field", "Type", "Null", "Key", "Default", "Extra")
			newRow[i-1] = models.CellValue{Type: models.Default, Column: column[0], Value: "DEFAULT", TableRowIndex: newRowTableIndex, TableColumnIndex: i}
		}
	}

	newInsert := models.DBDMLChange{
		Type:           models.DMLInsertType,
		Database:       table.GetDatabaseName(),
		Table:          table.GetTableName(),
		Values:         newRow,
		PrimaryKeyInfo: []models.PrimaryKeyInfo{{Name: "", Value: newRowUUID}},
	}

	usage.Feature(telemetry.RowInsert)
	*table.state.listOfDBChanges = append(*table.state.listOfDBChanges, newInsert)

	table.insertShownRecord(newRowTableIndex)
	table.AppendNewRow(newRow, newRowTableIndex, newRowUUID)

	_, firstVisibleColumn := table.GetSelection()
	table.StartEditingCell(newRowTableIndex, firstVisibleColumn, nil)
}

// copyCellValue returns the value a duplicate of the given cell is saved with.
// NULL, EMPTY and DEFAULT are shown as plain words, so the text of the cell is
// not enough to tell them apart from a string.
func (table *ResultsTable) copyCellValue(rowIndex, columnIndex int, columnName string) models.CellValue {
	cell := table.GetCell(rowIndex, columnIndex)
	text := cellText(cell)
	reference, _ := cell.GetReference().(string)

	changes := *table.state.listOfDBChanges
	for i := len(changes) - 1; i >= 0; i-- {
		change := changes[i]
		if change.Type != models.DMLInsertType || len(change.PrimaryKeyInfo) == 0 || change.PrimaryKeyInfo[0].Value != reference {
			continue
		}
		if index := valueIndex(change, columnName); index >= 0 {
			return change.Values[index]
		}
	}

	rowChange := table.changeOfRow(rowIndex)
	for i := len(changes) - 1; i >= 0; i-- {
		change := changes[i]
		if change.Type != models.DMLUpdateType || !rowHasKey(change, rowChange, false) {
			continue
		}
		if index := valueIndex(change, columnName); index >= 0 {
			return change.Values[index]
		}
	}

	// Editing a cell changes its text but not its reference, so the reference
	// only counts while both still match.
	if reference == text+"&" {
		switch text {
		case "NULL":
			return models.CellValue{Type: models.Null, Column: columnName, Value: text}
		case "EMPTY":
			return models.CellValue{Type: models.Empty, Column: columnName, Value: text}
		case "DEFAULT":
			return models.CellValue{Type: models.Default, Column: columnName, Value: text}
		}
	}

	return models.CellValue{Type: models.String, Column: columnName, Value: table.getRawCellValue(rowIndex, columnIndex)}
}

func (table *ResultsTable) insertShownRecord(rowIndex int) {
	table.state.shownRecords = slices.Insert(table.state.shownRecords, min(rowIndex, len(table.state.shownRecords)), nil)
}

func (table *ResultsTable) duplicateRow() {
	row, _ := table.GetSelection()
	if row <= 0 { // ignorer l'en-tête
		return
	}

	dbColumns := table.GetColumns()
	newRowTableIndex := row + 1 // table.GetRowCount()
	newRowUUID := uuid.New().String()
	newRow := make([]models.CellValue, len(dbColumns)-1)
	hasValue := false

	for i, column := range dbColumns {
		if i != 0 { // Skip the first row because they are the column names (e.x "Field", "Type", "Null", "Key", "Default", "Extra")
			newRow[i-1] = table.copyCellValue(row, i-1, column[0])
			newRow[i-1].TableRowIndex = newRowTableIndex
			newRow[i-1].TableColumnIndex = i
			if newRow[i-1].Type != models.Default {
				hasValue = true
			}
		}
	}
	if !hasValue {
		return
	}

	newInsert := models.DBDMLChange{
		Type:           models.DMLInsertType,
		Database:       table.GetDatabaseName(),
		Table:          table.GetTableName(),
		Values:         newRow,
		PrimaryKeyInfo: []models.PrimaryKeyInfo{{Name: "", Value: newRowUUID}},
	}

	usage.Feature(telemetry.RowInsert)
	*table.state.listOfDBChanges = append(*table.state.listOfDBChanges, newInsert)

	table.InsertRow(newRowTableIndex)
	table.insertShownRecord(newRowTableIndex)

	table.AppendNewRow(newRow, newRowTableIndex, newRowUUID)

	_, firstVisibleColumn := table.GetSelection()
	table.StartEditingCell(newRowTableIndex, firstVisibleColumn, nil)
}

func (table *ResultsTable) search() {
	if table.Editor != nil {
		App.SetFocus(table.Editor)
		table.Editor.Highlight()
		table.RemoveHighlightTable()
		table.SetIsFiltering(true)
		return
	}

	App.SetFocus(table.Filter.Input)
	table.RemoveHighlightTable()
	table.Filter.HighlightLocal()
	table.SetIsFiltering(true)

	if table.Filter.Input.GetText() == "/" {
		go table.Filter.Input.SetText("")
	}

	table.Filter.Input.SetAutocompleteFunc(func(currentText string) []string {
		split := strings.Split(currentText, " ")
		comparators := []string{
			"=", "!=",
			">", "<",
			">=", "<=",
			"between", "not between",
			"ilike", "not ilike",
			"in", "not in",
			"is", "is not",
			"like", "not like",
			"regexp", "not regexp",
		}

		matches := []string{}

		switch len(split) {
		case 1:
			cols := table.GetColumns()
			if len(cols) > 1 {
				for _, col := range cols[1:] {
					matches = append(matches, col[0])
				}
			}

		case 2:
			for _, comparator := range comparators {
				if strings.HasPrefix(comparator, split[1]) {
					matches = append(matches, fmt.Sprintf("%s %s", split[0], comparator))
				}
			}

		case 3:
			switch split[1] {
			case "not":
				comparators = []string{"between", "ilike", "in", "like", "regexp"}
			case "is":
				comparators = []string{"not", "null"}
			default:
				return matches
			}
			for _, comparator := range comparators {
				if strings.HasPrefix(comparator, split[2]) {
					matches = append(matches, fmt.Sprintf("%s %s %s", split[0], split[1], comparator))
				}
			}

		case 4:
			switch split[2] {
			case "not":
				comparators = []string{"null"}
			case "is":
				comparators = []string{"not", "null"}
			default:
				return matches
			}
			for _, comparator := range comparators {
				if strings.HasPrefix(comparator, split[3]) {
					matches = append(matches,
						fmt.Sprintf("%s %s %s %s", split[0], split[1], split[2], comparator),
					)
				}
			}
		}

		return matches
	})

	table.Filter.Input.SetAutocompletedFunc(func(text string, _ int, source int) bool {
		if source != tview.AutocompletedNavigate {
			inputText := strings.Split(table.Filter.Input.GetText(), " ")

			if len(inputText) == 1 {
				table.Filter.Input.SetText(fmt.Sprintf("%s =", text))
			} else if len(inputText) == 2 {
				table.Filter.Input.SetText(fmt.Sprintf("%s %s", inputText[0], text))
			}

			table.Filter.Input.SetText(text)
		}
		return source == tview.AutocompletedEnter || source == tview.AutocompletedClick
	})

	table.SetInputCapture(nil)
}

func (table *ResultsTable) FinishSettingValue() {
	table.SetIsEditing(false)
	table.SetInputCapture(table.tableInputCapture)
	App.SetFocus(table)
}

func (table *ResultsTable) GetItalicStyle() tcell.Style {
	return tcell.StyleDefault.Foreground(tview.Styles.InverseTextColor).Italic(true)
}

func (table *ResultsTable) ShowSidebar(show bool) {
	table.state.showSidebar = show

	if show {
		table.UpdateSidebar()

		if App.Config().SidebarOverlay {
			table.Page.SendToFront(pageNameSidebar)
			table.Page.ShowPage(pageNameSidebar)
		} else {
			table.SidebarContainer.AddItem(table.Sidebar, 0, 1, true)
		}
	} else {
		if App.Config().SidebarOverlay {
			table.Page.HidePage(pageNameSidebar)
		} else {
			table.SidebarContainer.RemoveItem(table.Sidebar)
		}
		App.SetFocus(table)
	}
}

func (table *ResultsTable) handleForeignKeyEnter(selectedRowIndex, selectedColumnIndex int) bool {
	if selectedRowIndex <= 0 {
		return false
	}

	if table.Menu != nil && table.Menu.GetSelectedOption() != 1 {
		return false
	}

	if !table.IsForeignKeyJumpSupportedProvider() {
		return false
	}

	columnName := table.GetColumnNameByIndex(selectedColumnIndex)
	if columnName == "" {
		return false
	}

	if !table.isForeignKeyColumn(columnName) {
		return false
	}

	target, ok := table.getForeignKeyJumpTarget(columnName)
	if !ok {
		return true
	}

	rawValue := table.getRawCellValue(selectedRowIndex, selectedColumnIndex)
	if !isNavigableForeignKeyValue(rawValue) {
		return true
	}

	if table.Home == nil || table.Filter == nil {
		return true
	}

	where := table.foreignKeyWhereClause(target.ReferencedColumn, rawValue)
	usage.Feature(telemetry.ForeignKeyJump)
	table.Home.ShowTableWithFilter(table.GetDatabaseName(), target.ReferencedTable, where)

	return true
}

// foreignKeyWhereClause builds the filter that selects the rows whose column
// equals the given raw cell value. Both foreign key jump directions use it.
func (table *ResultsTable) foreignKeyWhereClause(column, rawValue string) string {
	return fmt.Sprintf("WHERE %s = '%s'", table.DBDriver.FormatReference(column), escapeSingleQuotes(rawValue))
}

// handleReverseForeignKeyJump opens a picker with the tables that reference the
// selected row and, once one is chosen, opens it filtered to that row.
func (table *ResultsTable) handleReverseForeignKeyJump(selectedRowIndex int) {
	if selectedRowIndex <= 0 {
		return
	}

	// Query results from the editor have no table name and no menu.
	if table.Menu == nil || table.Menu.GetSelectedOption() != 1 || table.GetTableName() == "" {
		return
	}

	if !table.IsForeignKeyJumpSupportedProvider() {
		return
	}

	if table.Home == nil {
		return
	}

	// Reverse foreign-key discovery can be expensive on large MySQL catalogs.
	// Keep it off the Records path, and reuse its connection-scoped cache.
	if table.GetMetadataState(MetadataReferencingTables) != MetadataReady && table.state.referencingTables == nil {
		identity := table.metadataIdentityGenerationValue()
		database, name := table.GetDatabaseName(), table.GetTableName()
		table.metadataApplyMu.Lock()
		ctx := table.metadataContextForIdentityLocked(identity)
		key, done := table.requestMetadataWithContext(ctx, database, name, MetadataReferencingTables)
		table.metadataApplyMu.Unlock()
		go func() {
			if done != nil {
				<-done
			}
			table.queueMetadataUpdate(func() {
				if !table.isCurrentMetadataIdentity(identity, database, name) {
					return
				}
				status, value, err := table.metadataCacheForTable().result(key)
				if status != MetadataReady && status != MetadataFailed {
					return
				}
				table.applyMetadataResultForIdentity(identity, database, name, MetadataReferencingTables, status, value, err)
				if err != nil {
					table.SetError("Failed to load referencing tables: "+err.Error(), nil)
					return
				}
				// Use the current row, not an index captured before a refresh.
				row, _ := table.GetSelection()
				table.handleReverseForeignKeyJump(row)
			})
		}()
		return
	}
	entries, err := table.getReferencingEntries()
	if err != nil {
		table.SetError(err.Error(), nil)
		return
	}
	if len(entries) == 0 {
		table.SetError("No table references this table", nil)
		return
	}

	navigableEntries := make([]referencingTableEntry, 0, len(entries))
	navigableValues := make([]string, 0, len(entries))

	for _, entry := range entries {
		columnIndex := table.GetColumnIndexByName(entry.ReferencedColumn)
		if columnIndex < 0 {
			continue
		}

		rawValue := table.getRawCellValue(selectedRowIndex, columnIndex)
		if !isNavigableForeignKeyValue(rawValue) {
			continue
		}

		navigableEntries = append(navigableEntries, entry)
		navigableValues = append(navigableValues, rawValue)
	}

	if len(navigableEntries) == 0 {
		table.SetError("The selected row has no key value that referencing tables can be filtered by", nil)
		return
	}

	// MSSQL does not expose schemas in the tree yet, but reverse lookups can
	// return referencing tables from any schema. Preserve that schema so a
	// same-named table in the default schema cannot be opened by mistake.
	useSchemas := useQualifiedReferencingTables(table.DBDriver.UseSchemas(), table.DBDriver.GetProvider())

	closePicker := func() {
		mainPages.RemovePage(pageNameReferencingTables)
		App.SetFocus(table)
	}

	picker := NewReferencingTablesList(navigableEntries, useSchemas, func(index int) {
		closePicker()

		entry := navigableEntries[index]
		where := table.foreignKeyWhereClause(entry.Column, navigableValues[index])

		usage.Feature(telemetry.ReverseForeignKeyJump)
		table.Home.ShowTableWithFilter(table.GetDatabaseName(), entry.QualifiedTable(useSchemas), where)
	}, closePicker)

	mainPages.AddPage(pageNameReferencingTables, picker, true, true)
	App.SetFocus(picker.GetTable())
}

func (table *ResultsTable) getReferencingEntries() ([]referencingTableEntry, error) {
	if table.state.referencingTablesError != nil {
		return nil, fmt.Errorf("failed to load referencing tables: %w", table.state.referencingTablesError)
	}

	return buildReferencingEntries(table.state.referencingTables), nil
}

func (table *ResultsTable) shouldShowForeignKeyMarker(rowIndex, columnIndex int, rawValue string) bool {
	if table.Menu != nil && table.Menu.GetSelectedOption() != 1 {
		return false
	}

	if !table.IsForeignKeyJumpSupportedProvider() {
		return false
	}

	columnName := table.GetColumnNameByIndex(columnIndex)
	if columnName == "" || !table.isForeignKeyColumn(columnName) {
		return false
	}

	if _, ok := table.getForeignKeyJumpTarget(columnName); !ok {
		return false
	}

	if !isNavigableForeignKeyValue(rawValue) {
		return false
	}

	if isInsertedRow, _ := table.isAnInsertedRow(rowIndex); isInsertedRow {
		return false
	}

	cell := table.GetCell(rowIndex, columnIndex)
	if cell != nil {
		switch cell.BackgroundColor {
		case app.Styles.TableDeleteColor, app.Styles.TableChangeColor, app.Styles.TableInsertColor:
			return false
		}
	}

	return true
}

func (table *ResultsTable) isBinaryColumn(columnIndex int) bool {
	if table.Editor != nil || (table.Menu != nil && table.Menu.GetSelectedOption() != 1) {
		return false
	}
	columnName := table.GetColumnNameByIndex(columnIndex)
	for index, column := range table.GetColumns() {
		if index == 0 || len(column) < 2 || column[0] != columnName {
			continue
		}
		columnType, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(column[1])), "(")
		switch columnType {
		case "binary", "varbinary", "tinyblob", "blob", "mediumblob", "longblob", "image", "bytea", "fixedstring":
			return true
		}
	}
	return false
}

func (table *ResultsTable) setCellDisplayValue(cell *tview.TableCell, columnIndex int, raw string) {
	text, binary := helpers.BinaryDisplayValue(raw)
	if table.isBinaryColumn(columnIndex) {
		binary = true
		text = helpers.EncodeBinaryDisplayValue(raw)
	}
	if raw == "NULL&" || raw == "EMPTY&" || raw == "DEFAULT&" {
		delete(table.state.rawCellValues, cell)
		cell.SetText(strings.TrimSuffix(raw, "&"))
		return
	}
	switch cell.GetReference() {
	case "NULL&", "EMPTY&", "DEFAULT&":
		return
	}
	if binary {
		table.cacheRawCellValue(cell, raw, text)
		cell.SetText(text)
	} else {
		table.cacheRawCellValue(cell, raw, raw)
		cell.SetText(tview.Escape(raw))
	}
}

func (table *ResultsTable) cacheRawCellValue(cell *tview.TableCell, raw, shown string) {
	if raw == shown {
		delete(table.state.rawCellValues, cell)
		return
	}
	if table.state.rawCellValues == nil {
		table.state.rawCellValues = map[*tview.TableCell]string{}
	}
	table.state.rawCellValues[cell] = raw
}

func (table *ResultsTable) editedCellValue(rowIndex, columnIndex int, text string) string {
	cell := table.GetCell(rowIndex, columnIndex)
	_, binary := table.state.rawCellValues[cell]
	if !binary && !table.isBinaryColumn(columnIndex) {
		return text
	}
	if raw, ok := helpers.ParseBinaryDisplayValue(text); ok {
		return raw
	}
	return text
}

func (table *ResultsTable) applyCellEdit(rowIndex, columnIndex int, value models.CellValue) models.CellValue {
	cell := table.GetCell(rowIndex, columnIndex)
	text := value.Value.(string)
	if value.Type == models.String {
		value.Value = table.editedCellValue(rowIndex, columnIndex, text)
		switch cell.GetReference() {
		case "NULL&", "EMPTY&", "DEFAULT&":
			cell.SetReference(nil)
		}
	}
	cell.SetText(tview.Escape(text))
	table.cacheRawCellValue(cell, value.Value.(string), text)
	return value
}

func (table *ResultsTable) copySelectionValue() string {
	if len(table.state.markedRows) > 0 {
		return table.markedRowsToText()
	}
	row, col := table.GetSelection()
	return table.getRawCellValue(row, col)
}

func (table *ResultsTable) getRawCellValue(rowIndex, columnIndex int) string {
	cell := table.GetCell(rowIndex, columnIndex)
	if value, ok := table.state.rawCellValues[cell]; ok {
		return value
	}
	if cell == nil {
		return ""
	}
	return cellText(cell)
}

// columnHeaderName returns the undecorated column name for header cell col,
// ignoring display-only decorations such as the sort indicator.
func (table *ResultsTable) columnHeaderName(col int) string {
	cell := table.GetCell(0, col)
	if cell == nil {
		return ""
	}
	if name, ok := cell.GetReference().(string); ok {
		return name
	}
	return cellText(cell)
}

// cellText returns the value shown in a results cell. Cell text is stored
// tview-escaped so values like "[red]" or `["x"]` are not parsed as style or
// region tags; this undoes that escaping.
func cellText(cell *tview.TableCell) string {
	return tview.Unescape(cell.Text)
}

func (table *ResultsTable) isForeignKeyColumn(columnName string) bool {
	return table.state.foreignKeyColumns[columnName]
}

func (table *ResultsTable) getForeignKeyJumpTarget(columnName string) (foreignKeyJumpTarget, bool) {
	target, ok := table.state.foreignKeyJumpTargets[columnName]
	return target, ok
}

func (table *ResultsTable) rebuildForeignKeyJumpMetadata() {
	table.state.foreignKeyColumns = map[string]bool{}
	table.state.foreignKeyJumpTargets = map[string]foreignKeyJumpTarget{}

	if !table.IsForeignKeyJumpSupportedProvider() {
		return
	}

	if len(table.GetForeignKeys()) <= 1 {
		return
	}

	provider := table.DBDriver.GetProvider()
	headers := table.GetForeignKeys()[0]
	columnNameIndex, okColumn := foreignKeyHeaderIndex(headers, provider, "column_name", "from")
	foreignTableSchemaIndex, _ := foreignKeyHeaderIndex(headers, provider, "foreign_table_schema")
	referencedTableIndex, okTable := foreignKeyHeaderIndex(headers, provider, "foreign_table_name", "table", "referenced_table")
	referencedColumnIndex, okReferencedColumn := foreignKeyHeaderIndex(headers, provider, "foreign_column_name", "to", "referenced_column")
	constraintIndex, okConstraint := foreignKeyHeaderIndex(headers, provider, "constraint_name", "id")
	if !okColumn || !okTable || !okReferencedColumn || !okConstraint {
		return
	}

	constraintCounts := map[string]int{}
	for _, row := range table.GetForeignKeys()[1:] {
		if constraintIndex >= len(row) {
			continue
		}
		constraintName := strings.TrimSpace(row[constraintIndex])
		if constraintName == "" {
			continue
		}
		constraintCounts[constraintName]++
	}

	for _, row := range table.GetForeignKeys()[1:] {
		if columnNameIndex >= len(row) || referencedTableIndex >= len(row) || referencedColumnIndex >= len(row) || constraintIndex >= len(row) {
			continue
		}

		constraintName := strings.TrimSpace(row[constraintIndex])
		if constraintName == "" || constraintCounts[constraintName] != 1 {
			continue
		}

		columnName := strings.TrimSpace(row[columnNameIndex])
		foreignTableSchema := ""
		if foreignTableSchemaIndex >= 0 && foreignTableSchemaIndex < len(row) {
			foreignTableSchema = strings.TrimSpace(row[foreignTableSchemaIndex])
		}
		referencedTable := strings.TrimSpace(row[referencedTableIndex])
		referencedColumn := strings.TrimSpace(row[referencedColumnIndex])

		if columnName == "" || referencedTable == "" || referencedColumn == "" {
			continue
		}

		table.state.foreignKeyColumns[columnName] = true
		table.state.foreignKeyJumpTargets[columnName] = foreignKeyJumpTarget{
			ReferencedTable:  table.normalizeForeignKeyReferencedTable(referencedTable, foreignTableSchema),
			ReferencedColumn: referencedColumn,
		}
	}
}

func (table *ResultsTable) normalizeForeignKeyReferencedTable(referencedTable string, foreignTableSchema string) string {
	provider := table.DBDriver.GetProvider()
	if provider == drivers.DriverPostgres {
		if strings.Contains(referencedTable, ".") {
			return referencedTable
		}

		if foreignTableSchema != "" {
			return foreignTableSchema + "." + referencedTable
		}

		currentTable := table.GetTableName()
		if strings.Contains(currentTable, ".") {
			schema := strings.SplitN(currentTable, ".", 2)[0]
			if schema != "" {
				return schema + "." + referencedTable
			}
		}
	}

	return referencedTable
}

func (table *ResultsTable) IsForeignKeyJumpSupportedProvider() bool {
	provider := table.DBDriver.GetProvider()
	return provider == drivers.DriverPostgres || provider == drivers.DriverSqlite || provider == drivers.DriverMSSQL
}

func foreignKeyHeaderIndex(headers []string, provider string, keys ...string) (int, bool) {
	for i, header := range headers {
		normalized := strings.ToLower(strings.TrimSpace(header))
		for _, key := range keys {
			if normalized == key {
				return i, true
			}
		}
	}

	if provider == drivers.DriverPostgres {
		for i, header := range headers {
			normalized := strings.ToLower(strings.TrimSpace(header))
			for _, key := range keys {
				if strings.Contains(normalized, key) {
					return i, true
				}
			}
		}
	}

	return -1, false
}

func isNavigableForeignKeyValue(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}

	switch strings.ToUpper(trimmed) {
	case "NULL", "EMPTY", "DEFAULT", "NULL&", "EMPTY&", "DEFAULT&":
		return false
	default:
		return true
	}
}

func escapeSingleQuotes(value string) string {
	return strings.ReplaceAll(value, "'", "''")
}

func (table *ResultsTable) UpdateSidebar() {
	columns := table.GetColumns()
	selectedRow, _ := table.GetSelection()

	if selectedRow > 0 {

		if App.Config().SidebarOverlay {
			table.recomputeSidebarPosition()
		}

		table.Sidebar.Clear()

		isRecordsTab := table.Menu == nil || table.Menu.GetSelectedOption() == 1
		change := table.changeOfRow(selectedRow)
		table.Sidebar.shownRow = table.trackRow(selectedRow)

		for i := 1; i <= table.GetColumnCount(); i++ {
			name := table.columnHeaderName(i - 1)

			colType := ""
			if isRecordsTab && i < len(columns) {
				colType = columns[i][1]
			}

			sidebarWidth := table.getSidebarWidth()

			text := cellText(table.GetCell(selectedRow, i-1))
			title := name

			repeatCount := sidebarWidth - len(name) - len(colType) - 4 // idk why 4 is needed, but it works.

			if repeatCount <= 0 {
				repeatCount = 1
			}

			title += fmt.Sprintf("[%s]", app.Styles.SidebarTitleBorderColor) + strings.Repeat("-", repeatCount)
			title += colType

			pendingEditExist := false

			for _, dmlChange := range *table.state.listOfDBChanges {
				if dmlChange.Type == models.DMLUpdateType && valueIndex(dmlChange, name) >= 0 && rowHasKey(dmlChange, change, false) {
					pendingEditExist = true
					break
				}
			}

			table.Sidebar.AddField(title, text, sidebarWidth, pendingEditExist)
		}

	}
}

func (table *ResultsTable) getSidebarWidth() int {
	if App.Config().SidebarOverlay {
		_, _, tableInnerWidth, _ := table.GetInnerRect()
		return (tableInnerWidth / 4)
	}

	_, _, width, _ := table.SidebarContainer.GetInnerRect()

	return width
}

// Only used when AppConfig.SidebarOverlay is true.
func (table *ResultsTable) recomputeSidebarPosition() {
	tableX, _, _, tableHeight := table.GetRect()
	_, _, tableInnerWidth, _ := table.GetInnerRect()
	_, tableMenuY, _, tableMenuHeight := table.Menu.GetRect()
	_, _, _, tableFilterHeight := table.Filter.GetRect()
	_, _, _, tablePaginationHeight := table.Pagination.GetRect()

	sidebarWidth := (tableInnerWidth / 4)
	sidebarHeight := tableHeight + tableMenuHeight + tableFilterHeight + tablePaginationHeight + 1

	table.Sidebar.SetRect(tableX+tableInnerWidth-sidebarWidth, tableMenuY, sidebarWidth, sidebarHeight)
}

func (table *ResultsTable) isAnInsertedRow(rowIndex int) (isAnInsertedRow bool, DBChangeIndex int) {
	rowID := table.GetCell(rowIndex, 0).GetReference()

	for i, dmlChange := range *table.state.listOfDBChanges {
		if dmlChange.Type == models.DMLInsertType && dmlChange.PrimaryKeyInfo[0].Value == rowID {
			return true, i
		}
	}
	return false, -1
}

func (table *ResultsTable) colorChangedCells() {
	if table.GetTableName() == "" || len(*table.state.listOfDBChanges) == 0 {
		return
	}
	for row := 1; row < len(table.state.shownRecords); row++ {
		table.colorChangedRow(row)
	}
}

func (table *ResultsTable) colorChangedRow(rowIndex int) {
	change := table.changeOfRow(rowIndex)
	for _, dmlChange := range *table.state.listOfDBChanges {
		if !rowHasKey(dmlChange, change, false) {
			continue
		}

		switch dmlChange.Type {
		case models.DMLDeleteType:
			table.SetRowColor(rowIndex, app.Styles.TableDeleteColor)
			return
		case models.DMLUpdateType:
			for _, value := range dmlChange.Values {
				table.SetCellColor(rowIndex, table.GetColumnIndexByName(value.Column), app.Styles.TableChangeColor)
			}
		}
	}
}

func (table *ResultsTable) GetPrimitive() tview.Primitive {
	return table.Page
}

func (table *ResultsTable) showCSVExportModal() {
	databaseName := table.GetDatabaseName()
	tableName := table.GetTableName()
	isQueryResult := table.Editor != nil
	// Editor tabs are the only non-paginated ResultsTable instances. A table
	// view keeps both scopes even while its identity is still being populated.
	hasPagination := !isQueryResult

	rowCount := max(len(table.GetRecords())-1, 0)
	canExportAll := isQueryResult && table.canExportAllQueryResults()
	unavailableReason := ""
	if isQueryResult && !canExportAll {
		unavailableReason = table.queryExportAllUnavailableReason()
	}
	opts := CSVExportOptions{
		DatabaseName:               cmp.Or(databaseName, "database"),
		TableName:                  cmp.Or(tableName, "query_result"),
		HasPagination:              hasPagination,
		RowCount:                   rowCount,
		IsQueryResult:              isQueryResult,
		CanExportAll:               canExportAll,
		ExportAllUnavailableReason: unavailableReason,
	}

	modal := NewCSVExportModal(opts, func(filePath string, scope CSVExportScope, batchSize int) {
		query := table.lastEditorQuery()
		queryDatabase := table.state.lastEditorDatabase
		where := ""
		sort := ""
		if !isQueryResult {
			if table.Filter != nil {
				where = table.Filter.GetCurrentFilter()
			}
			sort = cmp.Or(table.GetCurrentSort(), table.GetPrimaryKeySort())
			if sort == "" {
				if records := table.GetRecords(); len(records) > 0 && len(records[0]) > 0 {
					sort = records[0][0] + " ASC"
				}
			}
		}

		run := table.beginCSVExport()
		run.finalPath = filePath
		App.SetFocus(table)
		App.ForceDraw()

		// Snapshot visible data on the UI loop. Edits/new queries can replace
		// or mutate the live Records slice while a file write is in progress.
		var visibleRecords [][]string
		if scope == ExportCurrentPage || scope == ExportVisibleResults || (isQueryResult && scope == ExportAllRecords) {
			for _, row := range table.GetRecords() {
				visibleRecords = append(visibleRecords, append([]string(nil), row...))
			}
		}
		go func() {
			if run.ctx.Err() != nil {
				return
			}

			progress := func(rows int) {
				table.updateCSVExportProgress(run, rows)
			}
			var exportErr error

			switch {
			case scope == ExportCurrentPage || scope == ExportVisibleResults || (isQueryResult && scope == ExportAllRecords):
				_, exportErr = table.exportRecordsWithContext(run.ctx, filePath, visibleRecords, isQueryResult, progress)
			case isQueryResult && scope == ExportAllResults:
				_, exportErr = table.exportAllQueryResults(run.ctx, filePath, queryDatabase, query, progress)
			case !isQueryResult && scope == ExportAllRecords:
				_, exportErr = table.exportAllRecordsInBatchesWithProgress(
					run.ctx, filePath, databaseName, tableName, where, sort, batchSize, progress,
				)
			default:
				exportErr = errors.New("unsupported CSV export scope")
			}

			if run.ctx.Err() != nil && exportErr == nil {
				exportErr = run.ctx.Err()
			}

			App.QueueUpdateDraw(func() {
				table.finishCSVExport(run, exportErr)
				App.ForceDraw()
			})
		}()
	})

	mainPages.AddPage(pageNameCSVExport, modal, true, true)
}

func (table *ResultsTable) canExportAllQueryResults() bool {
	query := table.lastEditorQuery()
	resultAvailable := table.state.editorResultAvailable || len(table.state.records) > 0
	if query == "" || !table.state.lastEditorQueryReplaySafe || !isReplaySafeQuery(query) || !resultAvailable {
		return false
	}
	_, streamingSupported := table.DBDriver.(drivers.QueryStreamer)
	return streamingSupported
}

func (table *ResultsTable) queryExportAllUnavailableReason() string {
	query := table.lastEditorQuery()
	if query == "" || !table.state.lastEditorQueryReplaySafe || !isReplaySafeQuery(query) {
		return "query is not classified as replay-safe"
	}
	if !table.state.editorResultAvailable && len(table.state.records) == 0 {
		return "no query result has been shown"
	}
	if table.DBDriver == nil {
		return "no streaming database driver is available"
	}
	if _, ok := table.DBDriver.(drivers.QueryStreamer); !ok {
		return "the database driver does not support streaming"
	}
	return "Export All is unavailable"
}

func (table *ResultsTable) lastEditorQuery() string {
	return table.state.lastEditorQuery
}

// exportCurrentPage exports the current page records (already in memory) to CSV.
// Returns the number of rows written (excluding header) and any error.
func (table *ResultsTable) exportCurrentPage(filePath string) (int, error) {
	return table.exportCurrentPageWithContext(context.Background(), filePath, nil)
}

func (table *ResultsTable) exportCurrentPageWithContext(ctx context.Context, filePath string, onProgress func(int)) (int, error) {
	return table.exportRecordsWithContext(ctx, filePath, table.GetRecords(), table.Editor != nil, onProgress)
}

func (table *ResultsTable) exportRecordsWithContext(ctx context.Context, filePath string, records [][]string, raw bool, onProgress func(int)) (rows int, err error) {
	started := time.Now()
	defer func() {
		logDatabaseOperation(ctx, "export_visible_results", started, map[string]any{
			"connection": table.connectionIdentifier,
			"rows":       rows,
		}, err)
	}()

	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	writer, err := helpers.NewCSVWriter(filePath)
	if err != nil {
		return 0, err
	}
	defer writer.Abort()

	if raw && len(records) > 0 {
		err = writer.WriteBatch(records[0], records[1:], true)
	} else {
		err = writer.WriteRecords(records, true)
	}
	if err != nil {
		return 0, err
	}
	if onProgress != nil {
		onProgress(writer.RowCount())
	}
	if err := ctx.Err(); err != nil {
		return writer.RowCount(), err
	}
	if err := writer.Commit(); err != nil {
		return writer.RowCount(), err
	}
	return writer.RowCount(), nil
}

// exportAllRecordsInBatches exports all records using bounded page fetching.
// It stops only when a returned page proves the end, never asking for an exact
// count and never consulting the interactive max_query_rows cap.
func (table *ResultsTable) exportAllRecordsInBatchesWithProgress(
	ctx context.Context,
	filePath, databaseName, tableName, where, sort string,
	batchSize int,
	onProgress func(int),
) (rows int, err error) {
	started := time.Now()
	defer func() {
		logDatabaseOperation(ctx, "export_all_records", started, map[string]any{
			"database": databaseName,
			"table":    tableName,
			"rows":     rows,
		}, err)
	}()

	if ctx == nil {
		ctx = context.Background()
	}
	if batchSize <= 0 {
		batchSize = defaultBatchSize
	}

	writer, err := helpers.NewCSVWriter(filePath)
	if err != nil {
		return 0, err
	}
	defer writer.Abort()

	for offset := 0; ; offset += batchSize {
		if err := ctx.Err(); err != nil {
			return writer.RowCount(), err
		}
		page, err := table.DBDriver.GetRecords(
			ctx, databaseName, tableName, where, sort, offset, batchSize,
		)
		if err != nil {
			return writer.RowCount(), err
		}
		if err := ctx.Err(); err != nil {
			return writer.RowCount(), err
		}

		if len(page.Rows) == 0 {
			break
		}
		if err := writer.WriteRecords(page.Rows, offset == 0); err != nil {
			return writer.RowCount(), err
		}
		if onProgress != nil {
			onProgress(writer.RowCount())
		}

		// A header-only batch is definitive even if a faulty driver reports a
		// stale HasNextPage flag.
		if len(page.Rows) <= 1 || !page.HasNextPage {
			break
		}
	}

	if err := ctx.Err(); err != nil {
		return writer.RowCount(), err
	}
	if err := writer.Commit(); err != nil {
		return writer.RowCount(), err
	}
	return writer.RowCount(), nil
}

// ExportAllQueryResults reexecutes one replay-safe editor statement and writes
// every streamed row. maxRows is deliberately zero: interactive result caps
// must never limit a full export. It is also the production-neutral seam used
// by the credential-free performance harness.
func ExportAllQueryResults(
	ctx context.Context,
	driver drivers.Driver,
	filePath, database, query string,
	onProgress func(int),
) (rows int, err error) {
	if !isReplaySafeQuery(query) {
		return 0, errors.New("query is not classified as replay-safe for Export All Results")
	}
	streamer, ok := driver.(drivers.QueryStreamer)
	if !ok {
		return 0, errors.New("driver does not support streaming Export All Results")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	writer, err := helpers.NewCSVWriter(filePath)
	if err != nil {
		return 0, err
	}
	defer writer.Abort()

	headerWritten := false
	var columns []string
	onBatch := func(batch drivers.QueryBatch) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		batchColumns := batch.Columns
		if len(batchColumns) == 0 {
			batchColumns = columns
		} else {
			columns = append(columns[:0], batchColumns...)
		}
		if len(batch.Rows) > 0 && len(batchColumns) == 0 {
			return errors.New("query stream returned rows without columns")
		}
		if err := writer.WriteBatch(batchColumns, batch.Rows, !headerWritten); err != nil {
			return err
		}
		if len(batchColumns) > 0 {
			headerWritten = true
		}
		if onProgress != nil {
			onProgress(writer.RowCount())
		}
		return ctx.Err()
	}

	result, err := streamer.StreamQuery(ctx, database, query, 0, onBatch)
	if err != nil {
		return writer.RowCount(), err
	}
	if err := ctx.Err(); err != nil {
		return writer.RowCount(), err
	}
	if !headerWritten && len(result.Columns) > 0 {
		if err := writer.WriteBatch(result.Columns, nil, true); err != nil {
			return writer.RowCount(), err
		}
		headerWritten = true
		if onProgress != nil {
			onProgress(writer.RowCount())
		}
	}
	if err := writer.Commit(); err != nil {
		return writer.RowCount(), err
	}
	return writer.RowCount(), nil
}

// exportAllQueryResults is the UI/logging wrapper around the production export
// seam above.
func (table *ResultsTable) exportAllQueryResults(
	ctx context.Context,
	filePath, database, query string,
	onProgress func(int),
) (rows int, err error) {
	started := time.Now()
	defer func() {
		logDatabaseOperation(ctx, "export_all_query_results", started, map[string]any{
			"connection": table.connectionIdentifier,
			"rows":       rows,
		}, err)
	}()

	return ExportAllQueryResults(ctx, table.DBDriver, filePath, database, query, onProgress)
}

func (table *ResultsTable) showExportSuccessModal(filePath string, rowCount int) {
	modal := tview.NewModal()
	modal.SetText(fmt.Sprintf("Successfully exported %d rows to:\n%s", rowCount, filePath))
	modal.AddButtons([]string{"OK"})
	modal.SetBackgroundColor(app.Styles.PrimitiveBackgroundColor)
	modal.SetBorderStyle(tcell.StyleDefault.Background(app.Styles.PrimitiveBackgroundColor))
	modal.SetTextColor(app.Styles.PrimaryTextColor)
	modal.SetButtonActivatedStyle(
		tcell.StyleDefault.
			Background(app.Styles.InverseTextColor).
			Foreground(app.Styles.ContrastSecondaryTextColor),
	)
	modal.SetDoneFunc(func(_ int, _ string) {
		mainPages.RemovePage(pageNameCSVExportSuccess)
	})

	mainPages.AddPage(pageNameCSVExportSuccess, modal, true, true)
	App.SetFocus(modal)
}

// openCellInExternalEditor opens the user's preferred editor to edit a cell value.
// It should be called within app.Suspend() to ensure the TUI is properly restored.
func openCellInExternalEditor(currentText string) string {
	usage.Feature(telemetry.ExternalEditor)
	tmpFile, err := os.CreateTemp("", "lazysql-cell-*.txt")
	if err != nil {
		logger.Error("Failed to create temporary file", map[string]any{"error": err.Error()})
		return currentText
	}
	defer os.Remove(tmpFile.Name())

	if _, err := tmpFile.WriteString(currentText); err != nil {
		logger.Error("Failed to write to temporary file", map[string]any{"error": err.Error()})
		if closeErr := tmpFile.Close(); closeErr != nil {
			logger.Error("Failed to close temporary file", map[string]any{"error": closeErr.Error()})
		}
		return currentText
	}

	if err := tmpFile.Close(); err != nil {
		logger.Error("Failed to close temporary file", map[string]any{"error": err.Error()})
		return currentText
	}

	editorParts := getCellEditorParts()
	editorArgs := append(editorParts[1:], tmpFile.Name())

	cmd := exec.Command(editorParts[0], editorArgs...) //nolint:gosec // editor comes from trusted $EDITOR env var
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		logger.Error("Error executing editor", map[string]any{"error": err.Error(), "command": cmd.String()})
		return currentText
	}

	updatedContent, err := os.ReadFile(tmpFile.Name())
	if err != nil {
		logger.Error("Failed to read from temporary file", map[string]any{"error": err.Error()})
		return currentText
	}

	return string(updatedContent)
}

// getCellEditorParts returns the editor command and its arguments for cell editing.
// Supports editor strings with flags like "code --wait" or "vim -u NONE".
func getCellEditorParts() []string {
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = os.Getenv("VISUAL")
	}
	if editor == "" {
		editor = "vi"
	}
	return strings.Fields(editor)
}
