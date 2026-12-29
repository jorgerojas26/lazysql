package app

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	cmd "github.com/jorgerojas26/lazysql/commands"
	"github.com/jorgerojas26/lazysql/models"
)

func TestParseKeyString(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    Key
		wantErr bool
	}{
		{
			name:  "single lowercase char",
			input: "q",
			want:  Key{Char: 'q'},
		},
		{
			name:  "single uppercase char",
			input: "G",
			want:  Key{Char: 'G'},
		},
		{
			name:  "single digit",
			input: "1",
			want:  Key{Char: '1'},
		},
		{
			name:  "special char slash",
			input: "/",
			want:  Key{Char: '/'},
		},
		{
			name:  "special key Ctrl+S",
			input: "Ctrl-S",
			want:  Key{Code: tcell.KeyCtrlS},
		},
		{
			name:  "special key Enter",
			input: "Enter",
			want:  Key{Code: tcell.KeyEnter},
		},
		{
			name:  "special key Esc",
			input: "Esc",
			want:  Key{Code: tcell.KeyEscape},
		},
		{
			name:    "unknown key returns error",
			input:   "NonExistentKey",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseKeyString(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseKeyString(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("parseKeyString(%q) = %+v, want %+v", tt.input, got, tt.want)
			}
		})
	}
}

func TestSetBindings(t *testing.T) {
	t.Run("rebinds existing command", func(t *testing.T) {
		group := Map{
			{Key: Key{Char: 'q'}, Cmd: cmd.Quit},
			{Key: Key{Char: 'j'}, Cmd: cmd.MoveDown},
		}

		bindings := map[string]string{
			"Quit": "x",
		}

		updated, err := setBindings(bindings, group, "test")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if updated[0].Key.Char != 'x' {
			t.Errorf("expected Quit to be rebound to 'x', got %+v", updated[0].Key)
		}

		if updated[1].Key.Char != 'j' {
			t.Errorf("expected MoveDown to remain 'j', got %+v", updated[1].Key)
		}
	})

	t.Run("rebinds to special key", func(t *testing.T) {
		group := Map{
			{Key: Key{Char: 'q'}, Cmd: cmd.Quit},
		}

		bindings := map[string]string{
			"Quit": "Esc",
		}

		updated, err := setBindings(bindings, group, "test")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if updated[0].Key.Code != tcell.KeyEscape {
			t.Errorf("expected Quit to be rebound to Esc, got %+v", updated[0].Key)
		}
	})

	t.Run("unknown command returns error", func(t *testing.T) {
		group := Map{
			{Key: Key{Char: 'q'}, Cmd: cmd.Quit},
		}

		bindings := map[string]string{
			"FakeCommand": "x",
		}

		_, err := setBindings(bindings, group, "test")
		if err == nil {
			t.Fatal("expected error for unknown command, got nil")
		}
	})

	t.Run("invalid key returns error", func(t *testing.T) {
		group := Map{
			{Key: Key{Char: 'q'}, Cmd: cmd.Quit},
		}

		bindings := map[string]string{
			"Quit": "BadKey",
		}

		_, err := setBindings(bindings, group, "test")
		if err == nil {
			t.Fatal("expected error for invalid key, got nil")
		}
	})

	t.Run("multiple bindings", func(t *testing.T) {
		group := Map{
			{Key: Key{Char: 'q'}, Cmd: cmd.Quit},
			{Key: Key{Char: 'j'}, Cmd: cmd.MoveDown},
			{Key: Key{Char: 'k'}, Cmd: cmd.MoveUp},
		}

		bindings := map[string]string{
			"Quit":   "x",
			"MoveUp": "p",
		}

		updated, err := setBindings(bindings, group, "test")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if updated[0].Key.Char != 'x' {
			t.Errorf("expected Quit rebound to 'x', got %+v", updated[0].Key)
		}
		if updated[1].Key.Char != 'j' {
			t.Errorf("expected MoveDown unchanged at 'j', got %+v", updated[1].Key)
		}
		if updated[2].Key.Char != 'p' {
			t.Errorf("expected MoveUp rebound to 'p', got %+v", updated[2].Key)
		}
	})
}

func saveKeymaps() map[string]Map {
	saved := make(map[string]Map, len(Keymaps.Groups))
	for k, v := range Keymaps.Groups {
		cp := make(Map, len(v))
		copy(cp, v)
		saved[k] = cp
	}
	return saved
}

func restoreKeymaps(saved map[string]Map) {
	for k, v := range saved {
		Keymaps.Groups[k] = v
	}
}

func TestApplyKeymapConfig(t *testing.T) {
	t.Run("nil config is no-op", func(t *testing.T) {
		err := ApplyKeymapConfig(nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("empty config is no-op", func(t *testing.T) {
		err := ApplyKeymapConfig(models.KeymapConfig{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("valid config rebinds key", func(t *testing.T) {
		saved := saveKeymaps()
		defer restoreKeymaps(saved)

		cfg := models.KeymapConfig{
			"home": {"Quit": "x"},
		}

		err := ApplyKeymapConfig(cfg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		group := Keymaps.Groups[HomeGroup]
		for _, bind := range group {
			if bind.Cmd == cmd.Quit {
				if bind.Key.Char != 'x' {
					t.Errorf("expected Quit rebound to 'x', got %+v", bind.Key)
				}
				return
			}
		}
		t.Error("Quit command not found in home group")
	})

	t.Run("global theme picker binding", func(t *testing.T) {
		saved := append(Map(nil), Keymaps.Global...)
		defer func() { Keymaps.Global = saved }()

		cfg := models.KeymapConfig{
			"GLOBAL": {"ThemePicker": "Ctrl-Y"},
		}

		if err := ApplyKeymapConfig(cfg); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := Keymaps.Global[0].Key.Code; got != tcell.KeyCtrlY {
			t.Errorf("ThemePicker key = %v, want Ctrl-Y", got)
		}
	})

	t.Run("case insensitive group name", func(t *testing.T) {
		saved := saveKeymaps()
		defer restoreKeymaps(saved)

		cfg := models.KeymapConfig{
			"Home": {"Quit": "x"},
		}

		err := ApplyKeymapConfig(cfg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		group := Keymaps.Groups[HomeGroup]
		for _, bind := range group {
			if bind.Cmd == cmd.Quit {
				if bind.Key.Char != 'x' {
					t.Errorf("expected Quit rebound to 'x', got %+v", bind.Key)
				}
				return
			}
		}
		t.Error("Quit command not found in home group")
	})

	t.Run("unknown group returns error", func(t *testing.T) {
		cfg := models.KeymapConfig{
			"nonexistent": {"Quit": "x"},
		}

		err := ApplyKeymapConfig(cfg)
		if err == nil {
			t.Fatal("expected error for unknown group, got nil")
		}
	})

	t.Run("unknown command in group returns error", func(t *testing.T) {
		cfg := models.KeymapConfig{
			"home": {"FakeCommand": "x"},
		}

		err := ApplyKeymapConfig(cfg)
		if err == nil {
			t.Fatal("expected error for unknown command, got nil")
		}
	})

	t.Run("invalid key string returns error", func(t *testing.T) {
		cfg := models.KeymapConfig{
			"home": {"Quit": "SuperBadKey"},
		}

		err := ApplyKeymapConfig(cfg)
		if err == nil {
			t.Fatal("expected error for invalid key, got nil")
		}
	})

	t.Run("rebinds special key in table group", func(t *testing.T) {
		saved := saveKeymaps()
		defer restoreKeymaps(saved)

		cfg := models.KeymapConfig{
			"table": {"Search": "Ctrl-F"},
		}

		err := ApplyKeymapConfig(cfg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		group := Keymaps.Groups[TableGroup]
		for _, bind := range group {
			if bind.Cmd == cmd.Search {
				if bind.Key.Code != tcell.KeyCtrlF {
					t.Errorf("expected Search rebound to Ctrl-F, got %+v", bind.Key)
				}
				return
			}
		}
		t.Error("Search command not found in table group")
	})

	t.Run("rebinds foreign key jump in table group", func(t *testing.T) {
		saved := saveKeymaps()
		defer restoreKeymaps(saved)

		cfg := models.KeymapConfig{
			"table": {"ForeignKeyJump": "F"},
		}

		if err := ApplyKeymapConfig(cfg); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		group := Keymaps.Groups[TableGroup]
		for _, bind := range group {
			if bind.Cmd == cmd.ForeignKeyJump {
				if bind.Key.Char != 'F' {
					t.Errorf("expected ForeignKeyJump rebound to 'F', got %+v", bind.Key)
				}
				return
			}
		}
		t.Error("ForeignKeyJump command not found in table group")
	})

	t.Run("multiple groups and bindings", func(t *testing.T) {
		saved := saveKeymaps()
		defer restoreKeymaps(saved)

		cfg := models.KeymapConfig{
			"home": {"Quit": "x"},
			"tree": {"GotoTop": "t"},
		}

		err := ApplyKeymapConfig(cfg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		homeGroup := Keymaps.Groups[HomeGroup]
		for _, bind := range homeGroup {
			if bind.Cmd == cmd.Quit {
				if bind.Key.Char != 'x' {
					t.Errorf("home: expected Quit rebound to 'x', got %+v", bind.Key)
				}
				break
			}
		}

		treeGroup := Keymaps.Groups[TreeGroup]
		for _, bind := range treeGroup {
			if bind.Cmd == cmd.GotoTop {
				if bind.Key.Char != 't' {
					t.Errorf("tree: expected GotoTop rebound to 't', got %+v", bind.Key)
				}
				break
			}
		}
	})
}

func TestForeignKeyJumpDefaultBinding(t *testing.T) {
	group := Keymaps.Groups[TableGroup]

	var bind *Bind
	for i := range group {
		if group[i].Cmd == cmd.ForeignKeyJump {
			bind = &group[i]
			break
		}
	}

	if bind == nil {
		t.Fatal("ForeignKeyJump command not found in table group")
	}

	if bind.Key.Code != tcell.KeyEnter {
		t.Errorf("expected ForeignKeyJump bound to Enter, got %+v", bind.Key)
	}

	if got := group.Resolve(tcell.NewEventKey(tcell.KeyEnter, 0, 0)); got != cmd.ForeignKeyJump {
		t.Errorf("expected Enter to resolve to ForeignKeyJump, got %s", got)
	}
}

func TestExportERDDefaultAndExistingTreeBinding(t *testing.T) {
	original := append(Map(nil), Keymaps.Groups[TreeGroup]...)
	t.Cleanup(func() { Keymaps.Groups[TreeGroup] = original })
	group := Keymaps.Groups[TreeGroup]
	if got := group.Resolve(tcell.NewEventKey(tcell.KeyRune, 'r', 0)); got != cmd.ExportERD {
		t.Fatalf("r resolves to %s", got)
	}
	if err := ApplyKeymapConfig(models.KeymapConfig{"Tree": {"GotoTop": "r"}}); err != nil {
		t.Fatal(err)
	}
	group = Keymaps.Groups[TreeGroup]
	if got := group.Resolve(tcell.NewEventKey(tcell.KeyRune, 'r', 0)); got != cmd.GotoTop {
		t.Fatalf("custom r resolves to %s", got)
	}
}

func TestExportERDConfigurable(t *testing.T) {
	original := append(Map(nil), Keymaps.Groups[TreeGroup]...)
	t.Cleanup(func() { Keymaps.Groups[TreeGroup] = original })
	if err := ApplyKeymapConfig(models.KeymapConfig{"Tree": {"GotoTop": "r", "ExportERD": "Ctrl-G"}}); err != nil {
		t.Fatal(err)
	}
	if got := Keymaps.Groups[TreeGroup].Resolve(tcell.NewEventKey(tcell.KeyCtrlG, 0, 0)); got != cmd.ExportERD {
		t.Fatalf("Ctrl-G resolves to %s", got)
	}
	if got := Keymaps.Groups[TreeGroup].Resolve(tcell.NewEventKey(tcell.KeyRune, 'r', 0)); got != cmd.GotoTop {
		t.Fatalf("r resolves to %s", got)
	}
}

func TestExportERDConflictFallsBackAndPreservesExistingTreeKey(t *testing.T) {
	original := append(Map(nil), Keymaps.Groups[TreeGroup]...)
	t.Cleanup(func() { Keymaps.Groups[TreeGroup] = original })
	if err := ApplyKeymapConfig(models.KeymapConfig{"Tree": {"ExportERD": "g"}}); err != nil {
		t.Fatal(err)
	}
	group := Keymaps.Groups[TreeGroup]
	if got := group.Resolve(tcell.NewEventKey(tcell.KeyRune, 'g', 0)); got != cmd.GotoTop {
		t.Fatalf("existing g binding resolves to %s", got)
	}
	if got := group.Resolve(tcell.NewEventKey(tcell.KeyRune, 'r', 0)); got != cmd.ExportERD {
		t.Fatalf("ERD fallback resolves to %s", got)
	}
}

func TestExportERDCtrlDConflictFallsBackAndPreservesPageNext(t *testing.T) {
	original := append(Map(nil), Keymaps.Groups[TreeGroup]...)
	t.Cleanup(func() { Keymaps.Groups[TreeGroup] = original })
	if err := ApplyKeymapConfig(models.KeymapConfig{"Tree": {"ExportERD": "Ctrl-D"}}); err != nil {
		t.Fatal(err)
	}
	group := Keymaps.Groups[TreeGroup]
	if got := group.Resolve(tcell.NewEventKey(tcell.KeyCtrlD, 0, 0)); got != cmd.PageNext {
		t.Fatalf("Ctrl-D should remain PageNext, got %s", got)
	}
	if got := group.Resolve(tcell.NewEventKey(tcell.KeyRune, 'r', 0)); got != cmd.ExportERD {
		t.Fatalf("ERD fallback resolves to %s", got)
	}
}

func TestERDViewerKeymapIsConfigurableAndScoped(t *testing.T) {
	original := append(Map(nil), Keymaps.Groups[ERDGroup]...)
	t.Cleanup(func() { Keymaps.Groups[ERDGroup] = original })
	if err := ApplyKeymapConfig(models.KeymapConfig{"ERD": {"ERDExportMermaid": "x"}}); err != nil {
		t.Fatal(err)
	}
	if got := Keymaps.Group(ERDGroup).Resolve(tcell.NewEventKey(tcell.KeyRune, 'x', 0)); got != cmd.ERDExportMermaid {
		t.Fatalf("custom ERD export key resolved to %s", got)
	}
	if got := Keymaps.Group(TreeGroup).Resolve(tcell.NewEventKey(tcell.KeyRune, 'r', 0)); got != cmd.ExportERD {
		t.Fatalf("adding the ERD viewer group changed the tree shortcut: %s", got)
	}
}

func TestERDViewerRejectsConflictingBindings(t *testing.T) {
	original := append(Map(nil), Keymaps.Groups[ERDGroup]...)
	t.Cleanup(func() { Keymaps.Groups[ERDGroup] = original })
	err := ApplyKeymapConfig(models.KeymapConfig{"ERD": {"ERDSelectNext": "c", "ERDToggleColumns": "c"}})
	if err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("expected duplicate ERD key to be rejected, got %v", err)
	}
}

func TestERDDetailShortcutsAreConfigurableAndScoped(t *testing.T) {
	original := append(Map(nil), Keymaps.Groups[ERDGroup]...)
	t.Cleanup(func() { Keymaps.Groups[ERDGroup] = original })
	if got := Keymaps.Group(ERDGroup).Resolve(tcell.NewEventKey(tcell.KeyRune, 't', tcell.ModNone)); got != cmd.ERDToggleDataTypes {
		t.Fatalf("default t command = %s", got)
	}
	if got := Keymaps.Group(ERDGroup).Resolve(tcell.NewEventKey(tcell.KeyRune, 'n', tcell.ModNone)); got != cmd.ERDToggleNullability {
		t.Fatalf("default n command = %s", got)
	}
	if err := ApplyKeymapConfig(models.KeymapConfig{"ERD": {"ERDToggleDataTypes": "x", "ERDToggleNullability": "y"}}); err != nil {
		t.Fatal(err)
	}
	if got := Keymaps.Group(ERDGroup).Resolve(tcell.NewEventKey(tcell.KeyRune, 'x', tcell.ModNone)); got != cmd.ERDToggleDataTypes {
		t.Fatalf("custom type toggle command = %s", got)
	}
	if got := Keymaps.Group(ERDGroup).Resolve(tcell.NewEventKey(tcell.KeyRune, 'y', tcell.ModNone)); got != cmd.ERDToggleNullability {
		t.Fatalf("custom nullability toggle command = %s", got)
	}
	if got := Keymaps.Group(TreeGroup).Resolve(tcell.NewEventKey(tcell.KeyRune, 't', tcell.ModNone)); got == cmd.ERDToggleDataTypes {
		t.Fatal("ERD detail shortcut leaked into the tree keymap")
	}
}

func TestERDDetailDefaultsDoNotOverrideExistingCustomKeys(t *testing.T) {
	original := append(Map(nil), Keymaps.Groups[ERDGroup]...)
	t.Cleanup(func() { Keymaps.Groups[ERDGroup] = original })
	if err := ApplyKeymapConfig(models.KeymapConfig{"ERD": {"ERDToggleColumns": "t"}}); err != nil {
		t.Fatalf("existing shortcut configuration should remain valid: %v", err)
	}
	group := Keymaps.Group(ERDGroup)
	if got := group.Resolve(tcell.NewEventKey(tcell.KeyRune, 't', tcell.ModNone)); got != cmd.ERDToggleColumns {
		t.Fatalf("existing custom t binding was changed to %s", got)
	}
	for _, bind := range group {
		if bind.Cmd == cmd.ERDToggleDataTypes && bind.Key == (Key{Char: 't'}) {
			t.Fatal("new default type shortcut silently collided with an existing custom binding")
		}
	}
}

func TestERDCloseRemainsAvailableWhenEscIsRemapped(t *testing.T) {
	original := append(Map(nil), Keymaps.Groups[ERDGroup]...)
	t.Cleanup(func() { Keymaps.Groups[ERDGroup] = original })
	if err := ApplyKeymapConfig(models.KeymapConfig{"ERD": {"ERDToggleColumns": "Esc"}}); err != nil {
		t.Fatal(err)
	}
	group := Keymaps.Group(ERDGroup)
	if got := group.Resolve(tcell.NewEventKey(tcell.KeyEscape, 0, 0)); got != cmd.ERDToggleColumns {
		t.Fatalf("Esc resolved to %s, want ERDToggleColumns", got)
	}
	closeBind := Bind{}
	found := false
	for _, bind := range group {
		if bind.Cmd == cmd.ERDClose {
			closeBind = bind
			found = true
			break
		}
	}
	if !found {
		t.Fatal("ERDClose was dropped after remapping Esc")
	}
	if closeBind.Key == (Key{Code: tcell.KeyEscape}) {
		t.Fatal("ERDClose kept the conflicting Esc binding")
	}
	var event *tcell.EventKey
	if closeBind.Key.Char != 0 {
		event = tcell.NewEventKey(tcell.KeyRune, closeBind.Key.Char, 0)
	} else {
		event = tcell.NewEventKey(closeBind.Key.Code, 0, 0)
	}
	if got := group.Resolve(event); got != cmd.ERDClose {
		t.Fatalf("fallback key %s resolved to %s", closeBind.Key.String(), got)
	}
}
