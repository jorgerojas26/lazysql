package components

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

const pageNameERDExport = "ERDExport"
const pageNameERDMessage = "ERDExportMessage"
const pageNameERDOverwrite = "ERDExportOverwrite"

func (home *Home) showERDExportModal(database string) {
	if database == "" {
		return
	}
	form := tview.NewForm()
	path := filepath.Join(getDefaultExportDir(), erdDefaultFileName(database))
	form.AddInputField("File Path", path, 0, nil, nil)
	form.AddButton("Export Mermaid", func() {
		path := strings.TrimSpace(form.GetFormItem(0).(*tview.InputField).GetText())
		if path == "" {
			showERDMessage("File path cannot be empty")
			return
		}
		if strings.ToLower(filepath.Ext(path)) != ".mmd" {
			showERDMessage("Use a .mmd file path")
			return
		}
		info, err := os.Lstat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			showERDMessage(err.Error())
			return
		}
		if err == nil {
			if !info.Mode().IsRegular() {
				showERDMessage("Destination is not a regular file")
				return
			}
			confirm := NewConfirmationModal(fmt.Sprintf("Overwrite existing file?\n%s", path))
			confirm.SetDoneFunc(func(index int, _ string) {
				mainPages.RemovePage(pageNameERDOverwrite)
				if index == 0 {
					mainPages.RemovePage(pageNameERDExport)
					home.runERDExport(database, path, true)
				}
			})
			mainPages.AddPage(pageNameERDOverwrite, confirm, true, true)
			App.SetFocus(confirm)
			return
		}
		mainPages.RemovePage(pageNameERDExport)
		home.runERDExport(database, path, false)
	})
	form.AddButton("Cancel", func() { mainPages.RemovePage(pageNameERDExport) })
	form.SetBorder(true).SetTitle("Export Mermaid ERD: " + database)
	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			mainPages.RemovePage(pageNameERDExport)
			return nil
		}
		return event
	})
	mainPages.AddPage(pageNameERDExport, form, true, true)
	App.SetFocus(form)
}

func erdDefaultFileName(database string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, database)
	if name == "" {
		name = "database"
	}
	return "lazysql_" + name + ".mmd"
}

func (home *Home) runERDExport(database, path string, overwrite bool) {
	loader, ok := home.DBDriver.(erd.Loader)
	if !ok {
		showERDMessage("ERD metadata is not supported by this driver")
		return
	}
	ctx, cancel := context.WithCancel(app.App.Context())
	status := tview.NewModal().SetText("Exporting ERD metadata. Press Esc to cancel.").AddButtons([]string{"Cancel"})
	status.SetDoneFunc(func(_ int, _ string) { cancel(); mainPages.RemovePage(pageNameERDMessage) })
	status.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			cancel()
			mainPages.RemovePage(pageNameERDMessage)
			return nil
		}
		return event
	})
	mainPages.AddPage(pageNameERDMessage, status, true, true)
	App.SetFocus(status)
	go func() {
		defer cancel()
		schema, err := loader.GetERDSchema(ctx, database)
		var diagram string
		if err == nil {
			diagram, err = erd.Mermaid(schema)
		}
		if err == nil {
			err = writeERDFile(ctx, path, []byte(diagram), overwrite)
		}
		App.QueueUpdateDraw(func() {
			if ctx.Err() != nil {
				return
			}
			mainPages.RemovePage(pageNameERDMessage)
			if err != nil {
				showERDMessage("ERD export failed: " + err.Error())
			} else {
				showERDMessage(fmt.Sprintf("Exported %d tables to:\n%s", len(schema.Tables), path))
			}
		})
	}()
}

func showERDMessage(message string) {
	modal := tview.NewModal().SetText(message).AddButtons([]string{"OK"})
	modal.SetDoneFunc(func(_ int, _ string) { mainPages.RemovePage(pageNameERDMessage) })
	mainPages.AddPage(pageNameERDMessage, modal, true, true)
	App.SetFocus(modal)
}

// writeERDFile creates a temporary file beside the destination. Link makes
// creation of a new destination exclusive; rename is used only after the user
// explicitly confirmed replacement of an existing file.
func writeERDFile(ctx context.Context, path string, data []byte, overwrite bool) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".lazysql_erd_*.tmp")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer os.Remove(temp)
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if overwrite {
		return os.Rename(temp, path)
	}
	if err := os.Link(temp, path); err != nil {
		return err
	}
	return nil
}
