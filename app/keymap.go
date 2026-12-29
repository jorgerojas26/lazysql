package app

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"

	cmd "github.com/jorgerojas26/lazysql/commands"
	"github.com/jorgerojas26/lazysql/helpers/logger"
	"github.com/jorgerojas26/lazysql/keymap"
	"github.com/jorgerojas26/lazysql/models"
)

// local alias added for clarity purpose
type (
	Bind = keymap.Bind
	Key  = keymap.Key
	Map  = keymap.Map
)

// KeymapSystem is the actual key mapping system.
// A map can have several groups. But it always has a "Global" one.
type KeymapSystem struct {
	Groups map[string]Map
	Global Map
}

func (c KeymapSystem) Group(name string) Map {
	// Lookup the group
	if group, ok := c.Groups[name]; ok {
		return group
	}

	// Did not find any maps. Return a empty one
	return Map{}
}

// Resolve translates a tcell.EventKey into a command based on the mappings in
// the global group
func (c KeymapSystem) Resolve(event *tcell.EventKey) cmd.Command {
	return c.Global.Resolve(event)
}

const (
	GlobalGroup       = "global"
	HomeGroup         = "home"
	TreeGroup         = "tree"
	TreeFilterGroup   = "treefilter"
	TableGroup        = "table"
	EditorGroup       = "editor"
	ConnectionGroup   = "connection"
	SidebarGroup      = "sidebar"
	QueryPreviewGroup = "querypreview"
	QueryHistoryGroup = "queryhistory"
	TabbedMenuGroup   = "tabbedmenu"
	JSONViewerGroup   = "jsonviewer"
	ERDGroup          = "erd"
)

// Define a global KeymapSystem object with default keybinds
var Keymaps = KeymapSystem{
	Global: Map{
		Bind{Key: Key{Code: tcell.KeyCtrlT}, Cmd: cmd.ThemePicker, Description: "Choose color theme"},
		Bind{Key: Key{Code: tcell.KeyF10}, Cmd: cmd.CheckForUpdates, Description: "Check for updates / upgrade LazySQL"},
		Bind{Key: Key{Code: tcell.KeyCtrlG}, Cmd: cmd.GenerateSQL, Description: "Generate SQL with AI (opt-in)"},
	},
	Groups: map[string]Map{
		HomeGroup: {
			Bind{Key: Key{Char: 'L'}, Cmd: cmd.MoveRight, Description: "Focus table"},
			Bind{Key: Key{Char: 'H'}, Cmd: cmd.MoveLeft, Description: "Focus tree"},
			Bind{Key: Key{Code: tcell.KeyCtrlE}, Cmd: cmd.SwitchToEditorView, Description: "Open SQL editor"},
			Bind{Key: Key{Code: tcell.KeyCtrlS}, Cmd: cmd.Save, Description: "Execute pending changes"},
			Bind{Key: Key{Char: 'q'}, Cmd: cmd.Quit, Description: "Quit"},
			Bind{Key: Key{Code: tcell.KeyBackspace2}, Cmd: cmd.SwitchToConnectionsView, Description: "Switch to connections list"},
			Bind{Key: Key{Char: '?'}, Cmd: cmd.HelpPopup, Description: "Help"},
			Bind{Key: Key{Code: tcell.KeyCtrlP}, Cmd: cmd.SearchGlobal, Description: "Global search"},
			Bind{Key: Key{Code: tcell.KeyCtrlUnderscore}, Cmd: cmd.ToggleQueryHistory, Description: "Toggle query history modal"},
			Bind{Key: Key{Char: 'T'}, Cmd: cmd.ToggleTree, Description: "Toggle file tree"},
			Bind{Key: Key{Char: '+'}, Cmd: cmd.WidenTree, Description: "Widen tree"},
			Bind{Key: Key{Char: '='}, Cmd: cmd.WidenTree, Description: "Widen tree"},
			Bind{Key: Key{Char: '-'}, Cmd: cmd.NarrowTree, Description: "Narrow tree"},
		},
		ConnectionGroup: {
			Bind{Key: Key{Char: 'n'}, Cmd: cmd.NewConnection, Description: "Create a new database connection"},
			Bind{Key: Key{Char: 'c'}, Cmd: cmd.Connect, Description: "Connect to database"},
			Bind{Key: Key{Code: tcell.KeyEnter}, Cmd: cmd.Connect, Description: "Connect to database"},
			Bind{Key: Key{Char: 'e'}, Cmd: cmd.EditConnection, Description: "Edit a database connection"},
			Bind{Key: Key{Char: 'd'}, Cmd: cmd.DeleteConnection, Description: "Delete a database connection"},
			Bind{Key: Key{Char: 'q'}, Cmd: cmd.Quit, Description: "Quit"},
		},
		TreeGroup: {
			Bind{Key: Key{Char: 'r'}, Cmd: cmd.ExportERD, Description: "View selected database/table ERD"},
			Bind{Key: Key{Char: 'g'}, Cmd: cmd.GotoTop, Description: "Go to top"},
			Bind{Key: Key{Char: 'G'}, Cmd: cmd.GotoBottom, Description: "Go to bottom"},
			Bind{Key: Key{Code: tcell.KeyEnter}, Cmd: cmd.Execute, Description: "Open"},
			Bind{Key: Key{Char: 'j'}, Cmd: cmd.MoveDown, Description: "Go down"},
			Bind{Key: Key{Code: tcell.KeyDown}, Cmd: cmd.MoveDown, Description: "Go down"},
			Bind{Key: Key{Code: tcell.KeyCtrlU}, Cmd: cmd.PagePrev, Description: "Go page up"},
			Bind{Key: Key{Code: tcell.KeyCtrlD}, Cmd: cmd.PageNext, Description: "Go page down"},
			Bind{Key: Key{Char: 'k'}, Cmd: cmd.MoveUp, Description: "Go up"},
			Bind{Key: Key{Code: tcell.KeyUp}, Cmd: cmd.MoveUp, Description: "Go up"},
			Bind{Key: Key{Char: '/'}, Cmd: cmd.Search, Description: "Search"},
			Bind{Key: Key{Char: 'n'}, Cmd: cmd.NextFoundNode, Description: "Go to next found node"},
			Bind{Key: Key{Char: 'N'}, Cmd: cmd.PreviousFoundNode, Description: "Go to previous found node"},
			Bind{Key: Key{Char: 'p'}, Cmd: cmd.PreviousFoundNode, Description: "Go to previous found node"},
			Bind{Key: Key{Char: 'P'}, Cmd: cmd.NextFoundNode, Description: "Go to next found node"},
			Bind{Key: Key{Char: 'c'}, Cmd: cmd.TreeCollapseAll, Description: "Collapse all"},
			Bind{Key: Key{Char: 'e'}, Cmd: cmd.ExpandAll, Description: "Expand all"},
			Bind{Key: Key{Char: 'R'}, Cmd: cmd.Refresh, Description: "Refresh tree"},
		},
		ERDGroup: {
			Bind{Key: Key{Char: 'k'}, Cmd: cmd.ERDSelectPrevious, Description: "Select previous ERD entity"},
			Bind{Key: Key{Char: 'j'}, Cmd: cmd.ERDSelectNext, Description: "Select next ERD entity"},
			Bind{Key: Key{Code: tcell.KeyEnter}, Cmd: cmd.ERDExpand, Description: "Expand selected entity relationships"},
			Bind{Key: Key{Code: tcell.KeyUp}, Cmd: cmd.ERDPanUp, Description: "Move ERD canvas up"},
			Bind{Key: Key{Code: tcell.KeyDown}, Cmd: cmd.ERDPanDown, Description: "Move ERD canvas down"},
			Bind{Key: Key{Code: tcell.KeyLeft}, Cmd: cmd.ERDPanLeft, Description: "Move ERD canvas left"},
			Bind{Key: Key{Code: tcell.KeyRight}, Cmd: cmd.ERDPanRight, Description: "Move ERD canvas right"},
			Bind{Key: Key{Char: 'c'}, Cmd: cmd.ERDToggleColumns, Description: "Fold/unfold ERD columns"},
			Bind{Key: Key{Char: 't'}, Cmd: cmd.ERDToggleDataTypes, Description: "Show/hide ERD data types"},
			Bind{Key: Key{Char: 'n'}, Cmd: cmd.ERDToggleNullability, Description: "Show/hide ERD nullability"},
			Bind{Key: Key{Char: 'm'}, Cmd: cmd.ERDExportMermaid, Description: "Export current ERD graph as Mermaid"},
			Bind{Key: Key{Char: 'i'}, Cmd: cmd.ERDDetails, Description: "Show selected entity details"},
			Bind{Key: Key{Code: tcell.KeyEscape}, Cmd: cmd.ERDClose, Description: "Close ERD viewer"},
		},
		TreeFilterGroup: {
			Bind{Key: Key{Code: tcell.KeyEscape}, Cmd: cmd.UnfocusTreeFilter, Description: "Unfocus tree filter"},
			Bind{Key: Key{Code: tcell.KeyEnter}, Cmd: cmd.CommitTreeFilter, Description: "Commit tree filter search"},
		},
		TableGroup: {
			Bind{Key: Key{Char: 'V'}, Cmd: cmd.ColumnVisibility, Description: "Choose visible columns (saved per table)"},
			Bind{Key: Key{Char: '/'}, Cmd: cmd.Search, Description: "Search"},
			Bind{Key: Key{Char: 'c'}, Cmd: cmd.Edit, Description: "Change cell"},
			Bind{Key: Key{Char: 'd'}, Cmd: cmd.Delete, Description: "Delete row"},
			Bind{Key: Key{Char: 'w'}, Cmd: cmd.GotoNext, Description: "Go to next cell"},
			Bind{Key: Key{Char: 'b'}, Cmd: cmd.GotoPrev, Description: "Go to previous cell"},
			Bind{Key: Key{Char: '$'}, Cmd: cmd.GotoEnd, Description: "Go to last cell"},
			Bind{Key: Key{Char: '0'}, Cmd: cmd.GotoStart, Description: "Go to first cell"},
			Bind{Key: Key{Char: 'y'}, Cmd: cmd.Copy, Description: "Copy cell value to clipboard (or marked rows if any)"},
			Bind{Key: Key{Char: 'Y'}, Cmd: cmd.CopyRowsAs, Description: "Copy marked rows (or current row) as SQL, Markdown, JSON, CSV"},
			Bind{Key: Key{Char: 'v'}, Cmd: cmd.RowRange, Description: "Select a live row range; Esc cancels"},
			Bind{Key: Key{Char: ' '}, Cmd: cmd.RowSelect, Description: "Toggle row or commit visual range"},
			Bind{Key: Key{Char: 'o'}, Cmd: cmd.AppendNewRow, Description: "Append new row"},
			Bind{Key: Key{Char: 'O'}, Cmd: cmd.DuplicateRow, Description: "Duplicate row"},
			Bind{Key: Key{Char: 'J'}, Cmd: cmd.SortDesc, Description: "Sort descending"},
			Bind{Key: Key{Char: 'R'}, Cmd: cmd.Refresh, Description: "Refresh the current table"},
			Bind{Key: Key{Char: '#'}, Cmd: cmd.ExactCount, Description: "Calculate or cancel exact row count"},
			Bind{Key: Key{Char: 'K'}, Cmd: cmd.SortAsc, Description: "Sort ascending"},
			Bind{Key: Key{Char: 'C'}, Cmd: cmd.SetValue, Description: "Toggle value menu to put values like NULL, EMPTY or DEFAULT"},
			// Tabs
			Bind{Key: Key{Char: '['}, Cmd: cmd.TabPrev, Description: "Switch to previous tab"},
			Bind{Key: Key{Char: ']'}, Cmd: cmd.TabNext, Description: "Switch to next tab"},
			Bind{Key: Key{Char: '{'}, Cmd: cmd.TabFirst, Description: "Switch to first tab"},
			Bind{Key: Key{Char: '}'}, Cmd: cmd.TabLast, Description: "Switch to last tab"},
			Bind{Key: Key{Char: 'X'}, Cmd: cmd.TabClose, Description: "Close tab"},
			// Pages
			Bind{Key: Key{Char: '>'}, Cmd: cmd.PageNext, Description: "Switch to next page"},
			Bind{Key: Key{Char: '<'}, Cmd: cmd.PagePrev, Description: "Switch to previous page"},
			Bind{Key: Key{Char: '1'}, Cmd: cmd.RecordsMenu, Description: "Switch to records menu"},
			Bind{Key: Key{Char: '2'}, Cmd: cmd.ColumnsMenu, Description: "Switch to columns menu"},
			Bind{Key: Key{Char: '3'}, Cmd: cmd.ConstraintsMenu, Description: "Switch to constraints menu"},
			Bind{Key: Key{Char: '4'}, Cmd: cmd.ForeignKeysMenu, Description: "Switch to foreign keys menu"},
			Bind{Key: Key{Char: '5'}, Cmd: cmd.IndexesMenu, Description: "Switch to indexes menu"},
			// Sidebar
			Bind{Key: Key{Char: 'S'}, Cmd: cmd.ToggleSidebar, Description: "Toggle sidebar"},
			Bind{Key: Key{Char: 's'}, Cmd: cmd.FocusSidebar, Description: "Focus sidebar"},
			Bind{Key: Key{Char: 'Z'}, Cmd: cmd.ShowRowJSONViewer, Description: "Toggle JSON viewer for row"},
			Bind{Key: Key{Char: 'z'}, Cmd: cmd.ShowCellJSONViewer, Description: "Toggle JSON viewer for cell"},
			// Foreign keys
			Bind{Key: Key{Char: 'f'}, Cmd: cmd.ReverseForeignKeyJump, Description: "Jump to a table referencing the current row"},
			// Export
			Bind{Key: Key{Char: 'E'}, Cmd: cmd.ExportCSV, Description: "Export to CSV"},
			// External editor
			Bind{Key: Key{Char: 'e'}, Cmd: cmd.OpenCellInExternalEditor, Description: "Edit cell in external editor"},
			// Foreign keys
			Bind{Key: Key{Code: tcell.KeyEnter}, Cmd: cmd.ForeignKeyJump, Description: "Jump to the referenced row (foreign key)"},
		},
		EditorGroup: {
			Bind{Key: Key{Code: tcell.KeyCtrlR}, Cmd: cmd.Execute, Description: "Execute query"},
			Bind{Key: Key{Code: tcell.KeyEscape}, Cmd: cmd.CancelQuery, Description: "Cancel active query; otherwise unfocus editor"},
			Bind{Key: Key{Code: tcell.KeyCtrlSpace}, Cmd: cmd.OpenInExternalEditor, Description: "Open in external editor"},
		},
		SidebarGroup: {
			Bind{Key: Key{Char: 's'}, Cmd: cmd.UnfocusSidebar, Description: "Focus table"},
			Bind{Key: Key{Char: 'S'}, Cmd: cmd.ToggleSidebar, Description: "Toggle sidebar"},
			Bind{Key: Key{Char: 'j'}, Cmd: cmd.MoveDown, Description: "Focus next field"},
			Bind{Key: Key{Char: 'k'}, Cmd: cmd.MoveUp, Description: "Focus previous field"},
			Bind{Key: Key{Char: 'g'}, Cmd: cmd.GotoStart, Description: "Focus first field"},
			Bind{Key: Key{Char: 'G'}, Cmd: cmd.GotoEnd, Description: "Focus last field"},
			Bind{Key: Key{Char: 'c'}, Cmd: cmd.Edit, Description: "Edit field"},
			Bind{Key: Key{Code: tcell.KeyEnter}, Cmd: cmd.CommitEdit, Description: "Add edit to pending changes"},
			Bind{Key: Key{Code: tcell.KeyEscape}, Cmd: cmd.DiscardEdit, Description: "Discard edit"},
			Bind{Key: Key{Char: 'C'}, Cmd: cmd.SetValue, Description: "Toggle value menu to put values like NULL, EMPTY or DEFAULT"},
			Bind{Key: Key{Char: 'y'}, Cmd: cmd.Copy, Description: "Copy value to clipboard"},
		},
		QueryPreviewGroup: {
			Bind{Key: Key{Code: tcell.KeyCtrlS}, Cmd: cmd.Save, Description: "Execute queries"},
			Bind{Key: Key{Char: 'q'}, Cmd: cmd.Quit, Description: "Quit"},
			Bind{Key: Key{Char: 'y'}, Cmd: cmd.Copy, Description: "Copy query to clipboard"},
			Bind{Key: Key{Char: 'd'}, Cmd: cmd.Delete, Description: "Delete query"},
		},
		QueryHistoryGroup: {
			Bind{Key: Key{Char: 's'}, Cmd: cmd.Save, Description: "Save query"},
			Bind{Key: Key{Char: 'd'}, Cmd: cmd.Delete, Description: "Delete query"},
			Bind{Key: Key{Char: 'q'}, Cmd: cmd.Quit, Description: "Quit"},
			Bind{Key: Key{Char: 'y'}, Cmd: cmd.Copy, Description: "Copy query to clipboard"},
			Bind{Key: Key{Char: '/'}, Cmd: cmd.Search, Description: "Search"},
			Bind{Key: Key{Code: tcell.KeyCtrlUnderscore}, Cmd: cmd.ToggleQueryHistory, Description: "Toggle query history modal"},
			Bind{Key: Key{Char: '['}, Cmd: cmd.TabPrev, Description: "Switch to previous tab"},
			Bind{Key: Key{Char: ']'}, Cmd: cmd.TabNext, Description: "Switch to next tab"},
		},
		JSONViewerGroup: {
			Bind{Key: Key{Char: 'Z'}, Cmd: cmd.ShowRowJSONViewer, Description: "Toggle JSON viewer"},
			Bind{Key: Key{Char: 'z'}, Cmd: cmd.ShowCellJSONViewer, Description: "Toggle JSON viewer"},
			Bind{Key: Key{Char: 'y'}, Cmd: cmd.Copy, Description: "Copy value to clipboard"},
			Bind{Key: Key{Char: 'w'}, Cmd: cmd.ToggleJSONViewerWrap, Description: "Toggle word wrap"},
		},
	},
}

var keyNameToCode = func() map[string]tcell.Key {
	keys := make(map[string]tcell.Key, len(tcell.KeyNames))
	for code, name := range tcell.KeyNames {
		keys[name] = code
	}
	return keys
}()

func parseKeyString(s string) (Key, error) {
	runes := []rune(s)
	if len(runes) == 1 {
		return Key{Char: runes[0]}, nil
	}

	if code, ok := keyNameToCode[s]; ok {
		return Key{Code: code}, nil
	}

	return Key{}, fmt.Errorf("unknown key: %s", s)
}

func setBindings(bindings map[string]string, group Map, groupName string) (Map, error) {
	for cmdName, keyStr := range bindings {
		key, err := parseKeyString(keyStr)
		if err != nil {
			return nil, fmt.Errorf("invalid key %q for command %s in group %s: %w", keyStr, cmdName, groupName, err)
		}

		found := false
		for index, bind := range group {
			if bind.Cmd.String() == cmdName {
				group[index].Key = key
				found = true
				break
			}
		}

		if !found {
			return nil, fmt.Errorf("command %s not found in group %s", cmdName, groupName)
		}
	}

	return group, nil
}

func ApplyKeymapConfig(keymaps models.KeymapConfig) error {
	if len(keymaps) == 0 {
		return nil
	}

	for groupName, bindings := range keymaps {
		groupKey := strings.ToLower(groupName)
		if groupKey == GlobalGroup {
			updated, err := setBindings(bindings, Keymaps.Global, groupName)
			if err != nil {
				return err
			}
			Keymaps.Global = updated
			continue
		}

		group, ok := Keymaps.Groups[groupKey]
		if !ok {
			return fmt.Errorf("unknown keymap group: %s", groupName)
		}

		defaults := append(Map(nil), group...)
		updated, err := setBindings(bindings, append(Map(nil), group...), groupName)
		if err != nil {
			return err
		}
		if groupKey == TreeGroup {
			// A pre-existing user binding takes precedence over the default.
			// Users can explicitly assign ExportERD another key.
			explicitERD := false
			for name := range bindings {
				if name == cmd.ExportERD.String() {
					explicitERD = true
				}
			}
			for i, bind := range updated {
				if bind.Cmd != cmd.ExportERD {
					continue
				}
				for j, other := range updated {
					if i == j || bind.Key != other.Key {
						continue
					}
					if explicitERD {
						fallbackKey := Key{}
						for _, defaultBind := range defaults {
							if defaultBind.Cmd == cmd.ExportERD {
								fallbackKey = defaultBind.Key
								break
							}
						}
						fallbackAvailable := true
						for j, candidate := range updated {
							if j != i && candidate.Key == fallbackKey {
								fallbackAvailable = false
								break
							}
						}
						if fallbackAvailable {
							updated[i].Key = fallbackKey
							logger.Warn("keymap: ERD shortcut conflicts; using the default ERD key instead", map[string]any{"key": bind.Key.String(), "conflict": other.Cmd.String(), "group": groupName})
						} else {
							updated = append(updated[:i], updated[i+1:]...)
							logger.Warn("keymap: ERD shortcut conflicts; disabled", map[string]any{"key": bind.Key.String(), "conflict": other.Cmd.String(), "group": groupName})
						}
					} else {
						updated = append(updated[:i], updated[i+1:]...)
						logger.Warn("keymap: ERD shortcut key already assigned; disabled", map[string]any{"key": bind.Key.String(), "conflict": other.Cmd.String(), "group": groupName})
					}
					break
				}
				break
			}
		}
		if groupKey == ERDGroup {
			explicit := make(map[string]bool, len(bindings))
			for name := range bindings {
				explicit[name] = true
			}
			for {
				resolved := false
				for i := 0; i < len(updated) && !resolved; i++ {
					for j := i + 1; j < len(updated); j++ {
						if updated[i].Key != updated[j].Key || updated[i].Cmd == updated[j].Cmd {
							continue
						}
						left, right := updated[i], updated[j]
						leftExplicit := explicit[left.Cmd.String()]
						rightExplicit := explicit[right.Cmd.String()]
						if leftExplicit && rightExplicit {
							return fmt.Errorf("key %s conflicts between %s and %s in group %s", left.Key, left.Cmd, right.Cmd, groupName)
						}
						if !leftExplicit && !rightExplicit {
							return fmt.Errorf("default key %s conflicts between %s and %s in group %s", left.Key, left.Cmd, right.Cmd, groupName)
						}
						drop := i
						preserved := right
						if leftExplicit {
							drop = j
							preserved = left
						}
						logger.Warn("keymap: explicit shortcut disables conflicting default", map[string]any{"key": left.Key.String(), "assigned": preserved.Cmd.String(), "disabled": updated[drop].Cmd.String(), "group": groupName})
						updated = append(updated[:drop], updated[drop+1:]...)
						resolved = true
						break
					}
				}
				if !resolved {
					break
				}
			}
			if !hasKeymapCommand(updated, cmd.ERDClose) {
				fallbackKey := erdCloseFallbackKey(updated)
				description := "Close ERD viewer"
				for _, defaultBind := range defaults {
					if defaultBind.Cmd == cmd.ERDClose {
						description = defaultBind.Description
						break
					}
				}
				updated = append(updated, Bind{Key: fallbackKey, Cmd: cmd.ERDClose, Description: description})
				logger.Warn("keymap: ERD close shortcut reassigned to keep the viewer closable", map[string]any{"key": fallbackKey.String(), "group": groupName})
			}
		}

		Keymaps.Groups[groupKey] = updated
	}

	return nil
}

func hasKeymapCommand(binds Map, command cmd.Command) bool {
	for _, bind := range binds {
		if bind.Cmd == command {
			return true
		}
	}
	return false
}

func erdCloseFallbackKey(binds Map) Key {
	used := make(map[Key]bool, len(binds))
	for _, bind := range binds {
		used[bind.Key] = true
	}
	candidates := []Key{{Char: 'q'}, {Char: 'Q'}, {Code: tcell.KeyCtrlQ}, {Char: 'x'}, {Char: 'X'}}
	for _, key := range candidates {
		if !used[key] {
			return key
		}
	}
	for r := 'a'; r <= 'z'; r++ {
		key := Key{Char: r}
		if !used[key] {
			return key
		}
		upper := Key{Char: r - 'a' + 'A'}
		if !used[upper] {
			return upper
		}
	}
	return Key{Char: 'q'}
}
