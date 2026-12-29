package components

import (
	"fmt"
	"sort"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/commands"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

type erdPicker struct {
	*tview.Flex
	database      string
	schema        erd.Schema
	tables        []erd.Table
	visible       []int
	table         *tview.Table
	filter        *tview.InputField
	hint          *tview.TextView
	wrapper       *tview.Flex
	searchVisible bool
	onSelect      func(erd.TableRef)
	onCancel      func()
	onHelp        func()
}

func newERDPicker(database string, onSelect func(erd.TableRef), onCancel func()) *erdPicker {
	picker := &erdPicker{
		Flex:     tview.NewFlex().SetDirection(tview.FlexRow),
		database: database,
		table:    tview.NewTable(),
		filter:   tview.NewInputField(),
		hint:     tview.NewTextView(),
		wrapper:  tview.NewFlex().SetDirection(tview.FlexRow),
		onSelect: onSelect,
		onCancel: onCancel,
	}

	picker.table.SetBorder(true)
	picker.table.SetBorderColor(app.Styles.PrimaryTextColor)
	picker.table.SetTitleColor(app.Styles.SecondaryTextColor)
	picker.table.SetTitleAlign(tview.AlignLeft)
	picker.table.SetSelectable(true, false)
	picker.table.SetFixed(1, 0)
	picker.table.SetSelectedStyle(tcell.StyleDefault.
		Background(app.Styles.SecondaryTextColor).
		Foreground(tview.Styles.ContrastSecondaryTextColor))

	picker.filter.SetLabel("Search tables: ")
	picker.filter.SetFieldBackgroundColor(app.Styles.PrimitiveBackgroundColor)
	picker.filter.SetFieldTextColor(app.Styles.PrimaryTextColor)
	picker.filter.SetLabelColor(app.Styles.SecondaryTextColor)
	picker.filter.SetChangedFunc(picker.fillTable)

	picker.hint.
		SetText("/ search    ↑/↓ · j/k move    Enter open    Esc/q close").
		SetTextAlign(tview.AlignCenter).
		SetTextColor(app.Styles.TertiaryTextColor)

	picker.AddItem(nil, 0, 1, false).
		AddItem(
			tview.NewFlex().SetDirection(tview.FlexColumn).
				AddItem(nil, 0, 1, false).
				AddItem(picker.wrapper, 0, 3, true).
				AddItem(nil, 0, 1, false),
			0, 3, true).
		AddItem(nil, 0, 1, false)

	picker.table.SetSelectedFunc(func(row, _ int) {
		if row <= 0 || row > len(picker.visible) {
			return
		}
		picker.selectTable(picker.tables[picker.visible[row-1]])
	})

	picker.table.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch {
		case event.Key() == tcell.KeyEscape, event.Rune() == 'q':
			picker.onCancel()
			return nil
		case event.Rune() == '/':
			picker.showSearchBar(true)
			return nil
		case event.Key() == tcell.KeyCtrlN, event.Rune() == 'j':
			return tcell.NewEventKey(tcell.KeyDown, 0, tcell.ModNone)
		case event.Key() == tcell.KeyCtrlP, event.Rune() == 'k':
			return tcell.NewEventKey(tcell.KeyUp, 0, tcell.ModNone)
		case app.Keymaps.Group(app.HomeGroup).Resolve(event) == commands.HelpPopup:
			if picker.onHelp != nil {
				picker.onHelp()
			}
			return nil
		}
		return event
	})

	picker.filter.SetDoneFunc(func(key tcell.Key) {
		switch key {
		case tcell.KeyEsc:
			picker.showSearchBar(false)
		case tcell.KeyEnter:
			row, _ := picker.table.GetSelection()
			if row > 0 && row <= len(picker.visible) {
				picker.selectTable(picker.tables[picker.visible[row-1]])
			}
		}
	})
	picker.filter.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyCtrlN:
			picker.moveSelection(1)
			return nil
		case tcell.KeyCtrlP:
			picker.moveSelection(-1)
			return nil
		}
		return event
	})

	picker.setStatus("Loading tables…")
	return picker
}

func (picker *erdPicker) moveSelection(delta int) {
	if len(picker.visible) == 0 {
		return
	}
	row, _ := picker.table.GetSelection()
	row = min(max(row+delta, 1), len(picker.visible))
	picker.table.Select(row, 0)
}

func (picker *erdPicker) selectTable(table erd.Table) {
	if picker.onSelect != nil {
		picker.onSelect(erd.TableRef{Schema: table.Schema, Name: table.Name})
	}
}

func (picker *erdPicker) setStatus(message string) {
	picker.visible = nil
	picker.table.Clear()
	picker.table.SetTitle(" Select table ")
	picker.table.SetCell(1, 0, tview.NewTableCell(message).
		SetTextColor(app.Styles.TertiaryTextColor).
		SetSelectable(false).
		SetExpansion(1))
	picker.showSearchBar(false)
}

func (picker *erdPicker) setSchema(schema erd.Schema) {
	picker.schema = schema
	picker.tables = append([]erd.Table(nil), schema.Tables...)
	sort.Slice(picker.tables, func(i, j int) bool {
		return picker.tables[i].Schema+"\x00"+picker.tables[i].Name < picker.tables[j].Schema+"\x00"+picker.tables[j].Name
	})
	if len(picker.tables) == 0 {
		picker.setStatus("No tables are visible in this database.")
		return
	}
	picker.fillTable("")
	picker.showSearchBar(false)
}

func (picker *erdPicker) fillTable(filter string) {
	picker.table.Clear()
	picker.visible = picker.visible[:0]

	for column, header := range []string{"TABLE", "COLUMNS", "FOREIGN KEYS"} {
		cell := tview.NewTableCell(header).
			SetTextColor(app.Styles.SecondaryTextColor).
			SetSelectable(false).
			SetExpansion(1)
		if column > 0 {
			cell.SetAlign(tview.AlignRight)
		}
		picker.table.SetCell(0, column, cell)
	}

	query := strings.ToLower(strings.TrimSpace(filter))
	for index, table := range picker.tables {
		name := displayERDTableName(picker.schema.Database, table.Schema, table.Name)
		if query != "" && !strings.Contains(strings.ToLower(name), query) {
			continue
		}
		links := 0
		for _, fk := range picker.schema.ForeignKeys {
			if (fk.FromSchema == table.Schema && fk.FromTable == table.Name) || (fk.ToSchema == table.Schema && fk.ToTable == table.Name) {
				links++
			}
		}
		picker.visible = append(picker.visible, index)
		row := len(picker.visible)
		picker.table.SetCell(row, 0, tview.NewTableCell(name).
			SetTextColor(app.Styles.PrimaryTextColor).
			SetExpansion(1))
		picker.table.SetCell(row, 1, tview.NewTableCell(fmt.Sprintf("%d", len(table.Columns))).
			SetTextColor(app.Styles.TertiaryTextColor).
			SetAlign(tview.AlignRight))
		picker.table.SetCell(row, 2, tview.NewTableCell(fmt.Sprintf("%d", links)).
			SetTextColor(app.Styles.TertiaryTextColor).
			SetAlign(tview.AlignRight))
	}

	if len(picker.visible) == 0 {
		picker.table.SetCell(1, 0, tview.NewTableCell("No matching tables").
			SetTextColor(app.Styles.TertiaryTextColor).
			SetSelectable(false).
			SetExpansion(1))
	}

	title := fmt.Sprintf(" Select table (%d) ", len(picker.visible))
	if query != "" {
		title = fmt.Sprintf(" Select table (%d/%d) ", len(picker.visible), len(picker.tables))
	}
	picker.table.SetTitle(title)
	picker.table.Select(1, 0)
	picker.table.ScrollToBeginning()
}

func (picker *erdPicker) showSearchBar(show bool) {
	picker.wrapper.Clear()
	picker.wrapper.AddItem(picker.table, 0, 1, true)

	if show {
		picker.searchVisible = true
		picker.wrapper.AddItem(picker.filter, 1, 0, true)
		picker.wrapper.AddItem(picker.hint, 1, 0, false)
		App.SetFocus(picker.filter)
		return
	}

	if picker.searchVisible {
		picker.searchVisible = false
		picker.filter.SetText("")
	}
	picker.wrapper.AddItem(picker.hint, 1, 0, false)
	App.SetFocus(picker.table)
}
