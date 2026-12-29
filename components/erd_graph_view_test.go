package components

import (
	"context"
	"testing"

	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
)

func TestERDGraphViewCloseRestoresTreeFocus(t *testing.T) {
	previousPages, previousFocus := mainPages, app.App.GetFocus()
	mainPages = tview.NewPages()
	tree := &Tree{TreeView: tview.NewTreeView()}
	mainPages.AddPage("home", tree, true, true)
	app.App.SetFocus(tree)
	t.Cleanup(func() {
		mainPages = previousPages
		app.App.SetFocus(previousFocus)
	})

	ctx, cancel := context.WithCancel(context.Background())
	view := &erdGraphView{home: &Home{Tree: tree}, ctx: ctx, cancel: cancel}
	mainPages.AddPage(pageNameERDView, tview.NewBox(), true, true)
	view.close()

	if mainPages.HasPage(pageNameERDView) {
		t.Fatal("closing the ERD viewer left its page open")
	}
	if app.App.GetFocus() != tree {
		t.Fatal("closing the ERD viewer did not restore focus to the tree")
	}
	if ctx.Err() == nil {
		t.Fatal("closing the ERD viewer did not cancel its metadata context")
	}
}
