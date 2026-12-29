package app

import (
	"fmt"
	"strings"

	"github.com/rivo/tview"
)

// BorderConfig is the [borders] section. Colors always follow the active theme.
type BorderConfig struct {
	Style string `toml:"style,omitempty"`
}

var defaultBorders = tview.Borders

// ApplyBorders replaces the line set used by every tview border. It must run
// before any component is created.
func ApplyBorders(style string) error {
	style = strings.ToLower(strings.TrimSpace(style))
	if style == "" {
		style = "auto"
	}
	tview.Borders = defaultBorders
	switch style {
	case "auto":
	case "single":
		tview.Borders.HorizontalFocus = tview.Borders.Horizontal
		tview.Borders.VerticalFocus = tview.Borders.Vertical
		tview.Borders.TopLeftFocus = tview.Borders.TopLeft
		tview.Borders.TopRightFocus = tview.Borders.TopRight
		tview.Borders.BottomLeftFocus = tview.Borders.BottomLeft
		tview.Borders.BottomRightFocus = tview.Borders.BottomRight
	case "double":
		tview.Borders.Horizontal = tview.BoxDrawingsDoubleHorizontal
		tview.Borders.Vertical = tview.BoxDrawingsDoubleVertical
		tview.Borders.TopLeft = tview.BoxDrawingsDoubleDownAndRight
		tview.Borders.TopRight = tview.BoxDrawingsDoubleDownAndLeft
		tview.Borders.BottomLeft = tview.BoxDrawingsDoubleUpAndRight
		tview.Borders.BottomRight = tview.BoxDrawingsDoubleUpAndLeft
		tview.Borders.LeftT = tview.BoxDrawingsDoubleVerticalAndRight
		tview.Borders.RightT = tview.BoxDrawingsDoubleVerticalAndLeft
		tview.Borders.TopT = tview.BoxDrawingsDoubleDownAndHorizontal
		tview.Borders.BottomT = tview.BoxDrawingsDoubleUpAndHorizontal
		tview.Borders.Cross = tview.BoxDrawingsDoubleVerticalAndHorizontal
	default:
		return fmt.Errorf("invalid border style %q (use auto, single or double)", style)
	}
	return nil
}
