package app

import (
	"reflect"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestPasteNewlineScreenReportsPastedLineFeedsAsEnter(t *testing.T) {
	sim := tcell.NewSimulationScreen("")
	screen := &pasteNewlineScreen{Screen: sim}
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()

	lineFeed := func() tcell.Event { return tcell.NewEventKey(tcell.KeyRune, '\n', tcell.ModNone) }
	key := func(ch rune) tcell.Event { return tcell.NewEventKey(tcell.KeyRune, ch, tcell.ModNone) }
	for _, ev := range []tcell.Event{
		lineFeed(), // Outside a paste Ctrl+J stays Ctrl+J.
		tcell.NewEventPaste(true),
		key('a'), lineFeed(),
		key('b'), key('\r'), lineFeed(),
		key('c'),
		tcell.NewEventPaste(false),
	} {
		if err := sim.PostEvent(ev); err != nil {
			t.Fatal(err)
		}
	}

	want := []string{"Ctrl+J", "paste-start", "Rune[a]", "Enter", "Rune[b]", "Enter", "Rune[c]", "paste-end"}
	if got := collectEvents(t, screen, len(want)); !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestPasteKeepsLineBreaksInTextArea(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pasted string
	}{
		{"LF", "a\nb\nc"},
		{"CR", "a\rb\rc"},
		{"CRLF", "a\r\nb\r\nc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pasteIntoTextArea(t, tc.pasted); got != "a\nb\nc" {
				t.Fatalf("text area = %q, want %q", got, "a\nb\nc")
			}
		})
	}
}

func collectEvents(t *testing.T, screen tcell.Screen, count int) []string {
	t.Helper()
	events := make(chan tcell.Event)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			ev := screen.PollEvent()
			select {
			case events <- ev:
			case <-stop:
				return
			}
		}
	}()

	var got []string
	for len(got) < count {
		select {
		case ev := <-events:
			switch e := ev.(type) {
			case *tcell.EventPaste:
				got = append(got, map[bool]string{true: "paste-start", false: "paste-end"}[e.Start()])
			case *tcell.EventKey:
				got = append(got, e.Name())
			default:
				got = append(got, "unexpected")
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out after %d events: %q, want %d", len(got), got, count)
		}
	}
	return got
}

func pasteIntoTextArea(t *testing.T, pasted string) string {
	t.Helper()
	sim := tcell.NewSimulationScreen("")
	screen := &pasteNewlineScreen{Screen: sim}
	area := tview.NewTextArea()

	app := tview.NewApplication()
	app.SetScreen(screen)
	if screen.initErr != nil {
		t.Fatal(screen.initErr)
	}
	app.SetRoot(area, true)

	drawn := make(chan struct{}, 1)
	app.SetAfterDrawFunc(func(tcell.Screen) {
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
		defer app.Stop()
		if !waitForDraw("the first draw") {
			return
		}
		events := append([]tcell.Event{tcell.NewEventPaste(true)}, pasteKeyEvents(pasted)...)
		events = append(events, tcell.NewEventPaste(false))
		for _, ev := range events {
			if err := sim.PostEvent(ev); err != nil {
				t.Errorf("posting event: %v", err)
				return
			}
		}
		// Pasting draws once it is delivered, so that draw means the area has the text.
		waitForDraw("the paste to be delivered")
	}()

	if err := app.Run(); err != nil {
		t.Fatal(err)
	}
	return area.GetText()
}

func pasteKeyEvents(text string) []tcell.Event {
	events := make([]tcell.Event, 0, len(text))
	for _, r := range text {
		events = append(events, tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
	}
	return events
}
