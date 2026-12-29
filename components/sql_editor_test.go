package components

import (
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestSQLEditorSubscribeAndPublishConcurrently(t *testing.T) {
	editor := NewSQLEditor("")
	start := make(chan struct{})

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		<-start
		for range 1000 {
			editor.Subscribe()
		}
	}()

	go func() {
		defer wg.Done()
		<-start
		for range 1000 {
			editor.Publish("key", "value")
		}
	}()

	close(start)
	wg.Wait()

	subscriber := editor.Subscribe()
	editor.Publish("key", "value")

	change := <-subscriber
	if change.Key != "key" || change.Value != "value" {
		t.Fatalf("unexpected state change: %#v", change)
	}
}

func TestSQLEditorPasteInsertsAtCursor(t *testing.T) {
	editor := NewSQLEditor("")
	editor.SetText("SELECT  FROM t", false)
	editor.cx = len("SELECT ")

	editor.PasteHandler()("a,\r\nb", nil)

	if got, want := editor.GetText(), "SELECT a,\nb FROM t"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	if editor.cy != 1 || editor.cx != 1 {
		t.Fatalf("cursor = (%d, %d), want (1, 1)", editor.cy, editor.cx)
	}

	editor.undo()
	if got, want := editor.GetText(), "SELECT  FROM t"; got != want {
		t.Fatalf("after undo text = %q, want %q", got, want)
	}
}

func TestSQLEditorReceivesPasteThroughAppRoot(t *testing.T) {
	editor := NewSQLEditor("")
	// Mirrors components.WithUpdates: the app pages sit in a Flex inside a Pages.
	inner := tview.NewPages()
	inner.AddPage("editor", editor, true, true)
	flex := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(inner, 0, 1, true)
	root := tview.NewPages()
	root.AddPage("application", flex, true, true)

	screen := tcell.NewSimulationScreen("")
	application := tview.NewApplication()
	application.SetScreen(screen)
	application.EnablePaste(true)
	application.SetRoot(root, true)

	drawn := make(chan struct{}, 1)
	application.SetAfterDrawFunc(func(tcell.Screen) {
		select {
		case drawn <- struct{}{}:
		default:
		}
	})
	go func() {
		timeout := time.After(5 * time.Second)
		waitForDraw := func(what string) bool {
			select {
			case <-drawn:
				return true
			case <-timeout:
				t.Errorf("timed out waiting for %s", what)
				return false
			}
		}
		defer application.Stop()
		if !waitForDraw("the first draw") {
			return
		}
		pasted := "select 1 from t"
		events := []tcell.Event{tcell.NewEventPaste(true)}
		for _, r := range pasted {
			events = append(events, tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
		}
		events = append(events, tcell.NewEventPaste(false))
		for _, ev := range events {
			for tries := 0; screen.PostEvent(ev) != nil; tries++ {
				if tries == 100 {
					t.Error("simulation screen rejected the paste events")
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			time.Sleep(2 * time.Millisecond)
		}
		waitForDraw("the paste to be delivered")
	}()

	if err := application.Run(); err != nil {
		t.Fatal(err)
	}
	if got := editor.GetText(); got != "select 1 from t" {
		t.Fatalf("editor text = %q, want the pasted text verbatim", got)
	}
}
