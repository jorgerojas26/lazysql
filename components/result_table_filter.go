package components

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/models"
)

type ResultsTableFilter struct {
	*tview.Flex
	Input         *tview.InputField
	Label         *tview.TextView
	currentFilter string
	subscribers   []chan models.StateChange
}

func NewResultsFilter() *ResultsTableFilter {
	recordsFilter := &ResultsTableFilter{
		Flex:  tview.NewFlex(),
		Input: tview.NewInputField(),
		Label: tview.NewTextView(),
	}
	filterBg := app.Styles.EditorStatusBarBackgroundColor
	recordsFilter.SetDirection(tview.FlexRowCSS)
	recordsFilter.SetTitleAlign(tview.AlignCenter)
	recordsFilter.SetBorderPadding(0, 0, 1, 1)
	recordsFilter.SetBackgroundColor(filterBg)
	recordsFilter.SetDrawFunc(func(screen tcell.Screen, x, y, width, height int) (int, int, int, int) {
		bgStyle := tcell.StyleDefault.Background(app.Styles.EditorStatusBarBackgroundColor)
		for row := y; row < y+height; row++ {
			for col := x; col < x+width; col++ {
				screen.SetContent(col, row, ' ', nil, bgStyle)
			}
		}
		if width <= 2 {
			return x, y, width, height
		}
		return x + 1, y, width - 2, height
	})

	recordsFilter.Label.SetBackgroundColor(filterBg)
	recordsFilter.Label.SetTextColor(app.Styles.TertiaryTextColor)
	recordsFilter.Label.SetText("WHERE")
	recordsFilter.Label.SetBorderPadding(0, 0, 0, 1)

	recordsFilter.Input.SetBackgroundColor(filterBg)
	recordsFilter.Input.SetPlaceholder("Enter a WHERE clause to filter the results")
	recordsFilter.Input.SetPlaceholderStyle(filterPlaceholderStyle())
	recordsFilter.Input.SetFieldBackgroundColor(filterBg)
	recordsFilter.Input.SetFieldTextColor(app.Styles.PrimaryTextColor)
	recordsFilter.Input.SetDoneFunc(func(key tcell.Key) {
		switch key {
		case tcell.KeyEnter:
			if recordsFilter.Input.GetText() != "" {
				recordsFilter.currentFilter = "WHERE " + recordsFilter.Input.GetText()
				recordsFilter.Publish("WHERE " + recordsFilter.Input.GetText())

			}
		case tcell.KeyEscape:
			if recordsFilter.Input.GetText() == "" {
				recordsFilter.currentFilter = ""
				recordsFilter.Input.SetText("")
			}

			recordsFilter.Publish("")

		}
	})
	recordsFilter.Input.SetAutocompleteStyles(app.Styles.PrimitiveBackgroundColor, tcell.StyleDefault.Foreground(tview.Styles.PrimaryTextColor).Background(tview.Styles.PrimitiveBackgroundColor), tcell.StyleDefault.Foreground(tview.Styles.SecondaryTextColor).Background(tview.Styles.PrimitiveBackgroundColor))

	recordsFilter.AddItem(recordsFilter.Label, 6, 0, false)
	recordsFilter.AddItem(recordsFilter.Input, 0, 1, false)

	return recordsFilter
}

func (filter *ResultsTableFilter) Subscribe() chan models.StateChange {
	subscriber := make(chan models.StateChange)
	filter.subscribers = append(filter.subscribers, subscriber)
	return subscriber
}

func (filter *ResultsTableFilter) Publish(message string) {
	for _, sub := range filter.subscribers {
		sub <- models.StateChange{
			Key:   eventResultsTableFiltering,
			Value: message,
		}
	}
}

func (filter *ResultsTableFilter) GetCurrentFilter() string {
	return filter.currentFilter
}

func (filter *ResultsTableFilter) SetCurrentFilterUnsafe(whereClause string) {
	trimmed := strings.TrimSpace(whereClause)
	if trimmed == "" {
		filter.currentFilter = ""
		filter.Input.SetText("")
		return
	}

	if strings.HasPrefix(strings.ToUpper(trimmed), "WHERE ") {
		filter.currentFilter = trimmed
		filter.Input.SetText(strings.TrimSpace(trimmed[6:]))
		return
	}

	filter.currentFilter = "WHERE " + trimmed
	filter.Input.SetText(trimmed)
}

// Function to blur
func (filter *ResultsTableFilter) RemoveHighlight() {
	filter.applyStripBackground()
	filter.Label.SetTextColor(app.Styles.InverseTextColor)
	filter.Input.SetPlaceholderStyle(filterPlaceholderStyle())
	filter.Input.SetFieldTextColor(app.Styles.InverseTextColor)
}

func (filter *ResultsTableFilter) RemoveLocalHighlight() {
	filter.applyStripBackground()
	filter.Label.SetTextColor(app.Styles.TertiaryTextColor)
	filter.Input.SetPlaceholderStyle(filterPlaceholderStyle())
	filter.Input.SetFieldTextColor(app.Styles.InverseTextColor)
}

func (filter *ResultsTableFilter) Highlight() {
	filter.applyStripBackground()
	filter.Label.SetTextColor(app.Styles.TertiaryTextColor)
	filter.Input.SetPlaceholderStyle(filterPlaceholderStyle())
	filter.Input.SetFieldTextColor(app.Styles.PrimaryTextColor)
}

func (filter *ResultsTableFilter) HighlightLocal() {
	filter.applyStripBackground()
	filter.Label.SetTextColor(app.Styles.TertiaryTextColor)
	filter.Input.SetPlaceholderStyle(filterPlaceholderStyle())
	filter.Input.SetFieldTextColor(app.Styles.PrimaryTextColor)
}

func (filter *ResultsTableFilter) applyStripBackground() {
	filterBg := app.Styles.EditorStatusBarBackgroundColor
	filter.SetBackgroundColor(filterBg)
	filter.Label.SetBackgroundColor(filterBg)
	filter.Input.SetBackgroundColor(filterBg)
	filter.Input.SetFieldBackgroundColor(filterBg)
}

func filterPlaceholderStyle() tcell.Style {
	return tcell.StyleDefault.
		Foreground(app.Styles.EditorStatusBarTextColor).
		Background(app.Styles.EditorStatusBarBackgroundColor).
		Dim(true)
}
