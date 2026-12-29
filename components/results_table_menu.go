package components

import (
	"fmt"

	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
)

type ResultsTableMenuState struct {
	SelectedOption int
}

type ResultsTableMenu struct {
	*tview.Flex
	state     *ResultsTableMenuState
	MenuItems []*tview.TextView
}

var menuItems = []string{
	menuRecords,
	menuColumns,
	menuConstraints,
	menuForeignKeys,
	menuIndexes,
}

func NewResultsTableMenu() *ResultsTableMenu {
	state := &ResultsTableMenuState{
		SelectedOption: 1,
	}

	menu := &ResultsTableMenu{
		Flex:  tview.NewFlex(),
		state: state,
	}

	menu.SetBorderPadding(0, 0, 1, 1)

	for i, item := range menuItems {
		label := fmt.Sprintf("%s [%d]", item, i+1)
		textview := tview.NewTextView().SetText(label)

		if i == 0 {
			textview.SetTextColor(app.Styles.SecondaryTextColor)
		} else {
			textview.SetTextColor(app.Styles.PrimaryTextColor)
		}

		menu.MenuItems = append(menu.MenuItems, textview)
		menu.AddItem(textview, len(label), 0, false)

		if i < len(menuItems)-1 {
			sep := tview.NewTextView().SetText(" | ")
			sep.SetTextColor(app.Styles.GraphicsColor)
			menu.AddItem(sep, 3, 0, false)
		}
	}

	return menu
}

// Getters and Setters
func (menu *ResultsTableMenu) GetSelectedOption() int {
	return menu.state.SelectedOption
}

func (menu *ResultsTableMenu) SetSelectedOption(option int) {
	if menu.state.SelectedOption != option {
		menu.state.SelectedOption = option

		for i, item := range menu.MenuItems {
			if i+1 == option {
				item.SetTextColor(app.Styles.SecondaryTextColor)
			} else {
				item.SetTextColor(app.Styles.PrimaryTextColor)
			}
		}
	}
}

func (menu *ResultsTableMenu) SetBlur() {
	for _, item := range menu.MenuItems {
		item.SetTextColor(app.Styles.InverseTextColor)
	}
}

func (menu *ResultsTableMenu) SetFocus() {
	for i, item := range menu.MenuItems {
		if i+1 == menu.GetSelectedOption() {
			item.SetTextColor(app.Styles.SecondaryTextColor)
		} else {
			item.SetTextColor(app.Styles.PrimaryTextColor)
		}
	}
}
