package components

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

const (
	pageNameERDExportForm    = "ERDExportForm"
	pageNameERDExportConfirm = "ERDExportConfirm"
	pageNameERDExportStatus  = "ERDExportStatus"
)

func (view *erdGraphView) openExportDialog() {
	if view == nil || view.ctx.Err() != nil {
		return
	}
	defaultPath := defaultERDExportPath(view.database, view.graph.Root.Name, time.Now())
	form := tview.NewForm().AddInputField("File Path", defaultPath, 0, nil, nil)
	form.AddButton("Export Mermaid", func() {
		field, ok := form.GetFormItemByLabel("File Path").(*tview.InputField)
		if !ok {
			view.updateFooter("Export failed: destination path is unavailable")
			return
		}
		path, err := normalizeERDExportPath(field.GetText())
		if err != nil {
			view.updateFooter("Export failed: " + err.Error())
			return
		}
		view.writeMermaid(path, false)
	})
	form.AddButton("Cancel", func() {
		mainPages.RemovePage(pageNameERDExportForm)
		App.SetFocus(view.canvas)
	})
	form.SetBorder(true).SetTitle(" Export ERD as Mermaid ")
	form.SetFieldStyle(tcell.StyleDefault.Background(app.Styles.SecondaryTextColor).Foreground(app.Styles.ContrastSecondaryTextColor))
	form.SetButtonStyle(tcell.StyleDefault.Background(app.Styles.InverseTextColor).Foreground(app.Styles.ContrastSecondaryTextColor))
	form.SetButtonActivatedStyle(tcell.StyleDefault.Background(app.Styles.SecondaryTextColor).Foreground(app.Styles.ContrastSecondaryTextColor))
	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			mainPages.RemovePage(pageNameERDExportForm)
			App.SetFocus(view.canvas)
			return nil
		}
		return event
	})
	mainPages.AddPage(pageNameERDExportForm, form, true, true)
	App.SetFocus(form)
}

func defaultERDExportPath(database, table string, now time.Time) string {
	base := safeERDFilename(database) + "_" + safeERDFilename(table) + "_" + now.Format("20060102_150405") + ".mmd"
	return filepath.Join(getDefaultExportDir(), base)
}

func safeERDFilename(value string) string {
	var result strings.Builder
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			result.WriteRune(r)
		} else if result.Len() > 0 && !strings.HasSuffix(result.String(), "_") {
			result.WriteByte('_')
		}
	}
	safe := strings.Trim(result.String(), "_")
	if safe == "" {
		return "erd"
	}
	return safe
}

func normalizeERDExportPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("file path is required")
	}
	if !strings.EqualFold(filepath.Ext(path), ".mmd") {
		path += ".mmd"
	}
	return path, nil
}

func (view *erdGraphView) writeMermaid(path string, overwrite bool) {
	if view.ctx.Err() != nil {
		return
	}
	if view.exportCancel != nil {
		view.exportCancel()
	}
	ctx, cancel := context.WithCancel(view.ctx)
	view.exportCancel = cancel
	graph := view.graph
	status := tview.NewModal().SetText("Writing Mermaid diagram…\nEsc to cancel").AddButtons([]string{"Cancel"})
	cancelExport := func() {
		cancel()
		view.exportCancel = nil
		mainPages.RemovePage(pageNameERDExportStatus)
		mainPages.RemovePage(pageNameERDExportForm)
		App.SetFocus(view.canvas)
	}
	status.SetDoneFunc(func(_ int, _ string) {
		cancelExport()
	})
	status.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			cancelExport()
			return nil
		}
		return event
	})
	mainPages.AddPage(pageNameERDExportStatus, status, true, true)
	App.SetFocus(status)
	go func() {
		err := erd.WriteMermaidFile(ctx, path, graph, overwrite)
		App.QueueUpdateDraw(func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			view.exportCancel = nil
			mainPages.RemovePage(pageNameERDExportStatus)
			if view.ctx.Err() != nil {
				return
			}
			if errors.Is(err, os.ErrExist) && !overwrite {
				view.confirmMermaidOverwrite(path)
				return
			}
			if err != nil {
				mainPages.RemovePage(pageNameERDExportForm)
				view.updateFooter("Export failed: " + err.Error())
				App.SetFocus(view.canvas)
				return
			}
			mainPages.RemovePage(pageNameERDExportForm)
			view.updateFooter("Mermaid saved: " + path)
			App.SetFocus(view.canvas)
			App.ForceDraw()
		})
	}()
}

func (view *erdGraphView) confirmMermaidOverwrite(path string) {
	modal := NewConfirmationModal(fmt.Sprintf("File already exists. Overwrite it?\n%s", path))
	modal.SetDoneFunc(func(_ int, label string) {
		mainPages.RemovePage(pageNameERDExportConfirm)
		if label == confirmationYes {
			view.writeMermaid(path, true)
			return
		}
		mainPages.RemovePage(pageNameERDExportForm)
		App.SetFocus(view.canvas)
	})
	mainPages.AddPage(pageNameERDExportConfirm, modal, true, true)
	App.SetFocus(modal)
}
