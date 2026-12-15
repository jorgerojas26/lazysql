package components

import (
	"context"
	"fmt"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/drivers"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

const pageNameERDView = "ERDView"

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
	page.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape || event.Key() == tcell.KeyRune && event.Rune() == 'q' {
			cancel()
			mainPages.RemovePage(pageNameERDView)
			return nil
		}
		return event
	})
	mainPages.AddPage(pageNameERDView, page, true, true)
	App.SetFocus(text)
	go func() {
		defer cancel()
		loader, ok := home.DBDriver.(erd.Loader)
		var schema erd.Schema
		var err error
		if !ok {
			err = fmt.Errorf("ERD metadata is not supported by this driver")
		} else {
			schema, err = loader.GetERDSchema(ctx, database)
		}
		title, diagram := "", ""
		if err == nil {
			title, diagram, err = erdViewContent(schema, tableSchema, tableName)
		}
		App.QueueUpdateDraw(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				mainPages.RemovePage(pageNameERDView)
				showERDMessage("Could not load ERD: " + err.Error())
				return
			}
			page.SetTitle(title)
			text.SetText(diagram + "\nEsc or q: close · j/k or arrows: scroll")
			text.ScrollToBeginning()
			App.SetFocus(text)
		})
	}()
}

func erdViewContent(schema erd.Schema, tableSchema, tableName string) (string, string, error) {
	if tableName != "" {
		related, err := erd.ConnectedSchema(schema, tableSchema, tableName)
		if err != nil {
			return "", "", err
		}
		schema = related
	}
	text, err := erd.Render(schema)
	if err != nil {
		return "", "", err
	}
	title := "ERD · " + schema.Database
	if tableName != "" {
		title += " · " + erd.Qualified(tableSchema, tableName) + " and connected tables"
	}
	return title, text, nil
}

func showERDMessage(message string) {
	modal := tview.NewModal().SetText(message).AddButtons([]string{"OK"})
	modal.SetDoneFunc(func(_ int, _ string) { mainPages.RemovePage(pageNameERDView) })
	mainPages.AddPage(pageNameERDView, modal, true, true)
	App.SetFocus(modal)
}
