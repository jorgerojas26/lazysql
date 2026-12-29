package app

import (
	"fmt"
)

const MaxERDInitialDepth = 5

// ERDSettings controls which metadata the ERD canvas displays and its initial
// relationship depth. The complete metadata remains available to exporters.
type ERDSettings struct {
	ShowDataTypes   bool `toml:"show_data_types"`
	ShowNullability bool `toml:"show_nullability"`
	ShowKeyMarkers  bool `toml:"show_key_markers"`
	InitialDepth    int  `toml:"initial_depth"`
}

func DefaultERDSettings() *ERDSettings {
	return &ERDSettings{ShowKeyMarkers: true, InitialDepth: 1}
}

func (settings ERDSettings) Validate() error {
	if settings.InitialDepth < 0 || settings.InitialDepth > MaxERDInitialDepth {
		return fmt.Errorf("invalid ERD initial_depth %d (use 0 through %d)", settings.InitialDepth, MaxERDInitialDepth)
	}
	return nil
}

// ERDSettings returns a copy of the active ERD settings.
func (a *Application) ERDSettings() ERDSettings {
	if a == nil || a.config == nil || a.config.ERD == nil {
		return *DefaultERDSettings()
	}
	return *a.config.ERD
}

// SaveERDSettings writes ERD settings into the active config file, preserving
// unknown keys in [erd] and settings in all other sections.
func (a *Application) SaveERDSettings(settings ERDSettings) error {
	return a.saveERDSettings(settings, map[string]any{
		"show_data_types":  settings.ShowDataTypes,
		"show_nullability": settings.ShowNullability,
		"show_key_markers": settings.ShowKeyMarkers,
		"initial_depth":    settings.InitialDepth,
	})
}

// SaveERDDisplayOptions persists only changed display keys. This lets an
// existing project config continue inheriting other ERD values from global config.
func (a *Application) SaveERDDisplayOptions(showDataTypes, showNullability bool) error {
	settings := a.ERDSettings()
	updates := make(map[string]any, 2)
	if settings.ShowDataTypes != showDataTypes {
		settings.ShowDataTypes = showDataTypes
		updates["show_data_types"] = showDataTypes
	}
	if settings.ShowNullability != showNullability {
		settings.ShowNullability = showNullability
		updates["show_nullability"] = showNullability
	}
	if len(updates) == 0 {
		return nil
	}
	return a.saveERDSettings(settings, updates)
}

func (a *Application) saveERDSettings(settings ERDSettings, updates map[string]any) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	if a == nil || a.config == nil {
		return fmt.Errorf("application configuration is unavailable")
	}
	path := a.config.activeConfigFile()
	table, err := readConfigTable(path)
	if err != nil {
		return err
	}
	section := configSection(table, "erd")
	for key, value := range updates {
		section[key] = value
	}
	if err := saveConfigTable(path, table, "erd", section); err != nil {
		return err
	}
	a.config.ERD = &settings
	return nil
}
