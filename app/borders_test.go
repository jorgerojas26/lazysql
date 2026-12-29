package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func restoreBorders(t *testing.T) {
	t.Helper()
	previous := tview.Borders
	t.Cleanup(func() { tview.Borders = previous })
}

func TestApplyBordersSelectsLineSet(t *testing.T) {
	restoreBorders(t)
	for _, tc := range []struct {
		style         string
		normal, focus rune
	}{
		{"auto", tview.BoxDrawingsLightHorizontal, tview.BoxDrawingsDoubleHorizontal},
		{"single", tview.BoxDrawingsLightHorizontal, tview.BoxDrawingsLightHorizontal},
		{"double", tview.BoxDrawingsDoubleHorizontal, tview.BoxDrawingsDoubleHorizontal},
	} {
		t.Run(tc.style, func(t *testing.T) {
			if err := ApplyBorders(tc.style); err != nil {
				t.Fatal(err)
			}
			if tview.Borders.Horizontal != tc.normal || tview.Borders.HorizontalFocus != tc.focus {
				t.Errorf("horizontal = %q/%q, want %q/%q", tview.Borders.Horizontal, tview.Borders.HorizontalFocus, tc.normal, tc.focus)
			}
			if tc.style == "double" && tview.Borders.Cross != tview.BoxDrawingsDoubleVerticalAndHorizontal {
				t.Errorf("cross = %q, want double", tview.Borders.Cross)
			}
			if tc.style != "double" && tview.Borders.Cross != tview.BoxDrawingsLightVerticalAndHorizontal {
				t.Errorf("cross = %q, want light", tview.Borders.Cross)
			}
		})
	}
}

func TestApplyBordersFollowsTheTheme(t *testing.T) {
	restoreBorders(t)
	previousTheme := Styles
	t.Cleanup(func() { Styles = previousTheme; tview.Styles = previousTheme.Theme })
	if err := ApplyTheme(ThemeConfig{Preset: "default", Colors: map[string]string{"Border": "#FF0000"}}); err != nil {
		t.Fatal(err)
	}
	for _, style := range []string{"auto", "single", "double"} {
		if err := ApplyBorders(style); err != nil {
			t.Fatal(err)
		}
		screen := tcell.NewSimulationScreen("UTF-8")
		if err := screen.Init(); err != nil {
			t.Fatal(err)
		}
		box := tview.NewBox().SetBorder(true)
		box.SetRect(0, 0, 8, 4)
		box.Draw(screen)
		_, _, borderStyle, _ := screen.GetContent(0, 0)
		screen.Fini()
		if got, _, _ := borderStyle.Decompose(); got != tcell.GetColor("#FF0000") {
			t.Errorf("style %s border color = %v, want the theme border color", style, got)
		}
	}
}

func TestApplyBordersResetsAndRejectsUnknownStyles(t *testing.T) {
	restoreBorders(t)
	if err := ApplyBorders("double"); err != nil {
		t.Fatal(err)
	}
	if err := ApplyBorders("none"); err == nil {
		t.Fatal("accepted an unknown border style")
	}
	if tview.Borders != defaultBorders {
		t.Error("unknown style left the previous line set in place")
	}
	if err := ApplyBorders("  SINGLE "); err != nil {
		t.Fatalf("style should be case and space insensitive: %v", err)
	}
	if err := ApplyBorders(""); err != nil {
		t.Fatal(err)
	}
	if tview.Borders != defaultBorders {
		t.Error("empty style did not restore the default line set")
	}
}

func TestBorderConfigLocalPrecedence(t *testing.T) {
	restoreBorders(t)
	global := "[[database]]\nName = 'prod'\nURL = 'postgres://${env:DB_PASS}@host/db'\n\n[borders]\nstyle = 'double'\n\n[other]\nkeep = true\n"
	local := "[borders]\nstyle = 'single'\nextra = 'still-here'\n\n[project]\nkeep = true\n"
	globalPath, localPath := loadProjectConfig(t, global, local)
	t.Cleanup(func() { App.config = &Config{ConfigFile: globalPath} })

	if App.config.Borders == nil || App.config.Borders.Style != "single" {
		t.Fatalf("merged borders = %+v", App.config.Borders)
	}
	if localTable := readTable(t, localPath); localTable["borders"].(map[string]any)["extra"] != "still-here" {
		t.Fatal("unknown border option removed")
	}
	if got := readFile(t, globalPath); got != global {
		t.Fatal("global config changed")
	}
	if tview.Borders.Cross != tview.BoxDrawingsLightVerticalAndHorizontal {
		t.Error("local border style was not applied")
	}
}

func TestLoadConfigRejectsInvalidBorderStyle(t *testing.T) {
	restoreBorders(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[borders]\nstyle = 'none'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	previous := App.config
	t.Cleanup(func() { App.config = previous })
	App.config = &Config{ConfigFile: path}
	if err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "invalid border style") {
		t.Fatalf("LoadConfig error = %v, want an invalid border style error", err)
	}
}

func TestThemeChangeKeepsBorderStyle(t *testing.T) {
	restoreBorders(t)
	previousTheme := Styles
	t.Cleanup(func() {
		Styles = previousTheme
		tview.Styles = previousTheme.Theme
		themeRenderer.mu.Lock()
		themeRenderer.target, themeRenderer.sources = nil, nil
		themeRenderer.fg, themeRenderer.bg = nil, nil
		themeRenderer.mu.Unlock()
	})
	if err := ApplyBorders("double"); err != nil {
		t.Fatal(err)
	}
	if err := ApplyTheme(ThemeConfig{Preset: "light"}); err != nil {
		t.Fatal(err)
	}
	if tview.Borders.Cross != tview.BoxDrawingsDoubleVerticalAndHorizontal {
		t.Error("applying a theme changed the border style runes")
	}
}
