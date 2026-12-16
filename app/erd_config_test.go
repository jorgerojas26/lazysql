package app

import (
	"os"
	"strings"
	"testing"
)

func TestDefaultERDSettingsAndLegacyConfig(t *testing.T) {
	global, _ := loadProjectConfig(t, credentialedGlobalConfig, "")
	settings := App.ERDSettings()
	if settings.ShowDataTypes || settings.ShowNullability || !settings.ShowKeyMarkers || settings.InitialDepth != 1 {
		t.Fatalf("legacy config defaults = %+v", settings)
	}
	if err := App.SaveERDSettings(settings); err != nil {
		t.Fatal(err)
	}
	App.config = defaultConfig()
	App.config.ConfigFile = global
	if err := LoadConfig(global); err != nil {
		t.Fatal(err)
	}
	if got := App.ERDSettings(); got != settings {
		t.Fatalf("reloaded ERD settings = %+v, want %+v", got, settings)
	}
}

func TestERDSettingsPersistToLocalConfigAndPreserveUnknownKeys(t *testing.T) {
	global := credentialedGlobalConfig + "\n[erd]\nshow_data_types = true\ninitial_depth = 2\n"
	local := "[erd]\nshow_data_types = false\ncustom_option = 'keep-me'\n"
	globalPath, localPath := loadProjectConfig(t, global, local)
	if got := App.ERDSettings(); got.ShowDataTypes || got.ShowNullability || !got.ShowKeyMarkers || got.InitialDepth != 2 {
		t.Fatalf("local/global merged settings = %+v", got)
	}
	want := ERDSettings{ShowDataTypes: true, ShowNullability: true, ShowKeyMarkers: false, InitialDepth: 3}
	if err := App.SaveERDSettings(want); err != nil {
		t.Fatal(err)
	}
	localText := readFile(t, localPath)
	for _, value := range []string{"custom_option", "keep-me", "show_data_types = true", "show_nullability = true", "show_key_markers = false", "initial_depth = 3"} {
		if !strings.Contains(localText, value) {
			t.Errorf("local ERD config missing %q:\n%s", value, localText)
		}
	}
	if readFile(t, globalPath) != global {
		t.Fatal("saving local ERD settings modified the global file")
	}
	if strings.Contains(localText, "user:pass") || strings.Contains(localText, "database") {
		t.Fatalf("saving local ERD settings copied credentials or connections:\n%s", localText)
	}
}

func TestSaveERDSettingsRejectsInvalidDepthWithoutChangingConfig(t *testing.T) {
	globalPath, _ := loadProjectConfig(t, credentialedGlobalConfig, "")
	before := readFile(t, globalPath)
	settings := App.ERDSettings()
	settings.InitialDepth = MaxERDInitialDepth + 1
	if err := App.SaveERDSettings(settings); err == nil {
		t.Fatal("invalid initial_depth was saved")
	}
	if readFile(t, globalPath) != before {
		t.Fatal("invalid ERD setting modified config.toml")
	}
}

func TestSaveERDDisplayOptionsOnlyOverridesChangedLocalKeys(t *testing.T) {
	global := credentialedGlobalConfig + "\n[erd]\nshow_data_types = false\nshow_nullability = true\nshow_key_markers = false\ninitial_depth = 4\n"
	local := "[erd]\ncustom_option = 'keep-me'\n"
	globalPath, localPath := loadProjectConfig(t, global, local)
	if err := App.SaveERDDisplayOptions(true, true); err != nil {
		t.Fatal(err)
	}
	localSection, _ := readTable(t, localPath)["erd"].(map[string]any)
	if localSection["show_data_types"] != true {
		t.Fatalf("local config did not persist changed type option: %v", localSection)
	}
	for _, inherited := range []string{"show_nullability", "show_key_markers", "initial_depth"} {
		if _, exists := localSection[inherited]; exists {
			t.Errorf("local config unexpectedly copied inherited key %q", inherited)
		}
	}
	if localSection["custom_option"] != "keep-me" {
		t.Error("unknown local ERD option was removed")
	}
	if readFile(t, globalPath) != global {
		t.Error("saving a local display option modified the global config")
	}
}

func TestLoadConfigRejectsERDInitialDepthOutsideBounds(t *testing.T) {
	global, _ := loadProjectConfig(t, credentialedGlobalConfig, "")
	if err := os.WriteFile(global, []byte(credentialedGlobalConfig+"\n[erd]\ninitial_depth = 6\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	App.config = defaultConfig()
	App.config.ConfigFile = global
	err := LoadConfig(global)
	if err == nil || !strings.Contains(err.Error(), "initial_depth") {
		t.Fatalf("LoadConfig error = %v, want ERD initial_depth validation error", err)
	}
}
