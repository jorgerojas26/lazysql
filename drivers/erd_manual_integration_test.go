package drivers

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/jorgerojas26/lazysql/internal/erd"
	"github.com/jorgerojas26/lazysql/models"
)

// Run against the existing Docker fixtures with LAZYSQL_MANUAL_FIXTURES=1.
func TestERDManualFixtures(t *testing.T) {
	if os.Getenv("LAZYSQL_MANUAL_FIXTURES") != "1" {
		t.Skip("manual database fixtures are not enabled")
	}
	var config struct {
		Databases []models.Connection `toml:"database"`
	}
	if _, err := toml.DecodeFile("../.lazysql.toml", &config); err != nil {
		t.Fatal(err)
	}
	for _, connection := range config.Databases {
		t.Run(connection.Provider, func(t *testing.T) {
			var driver Driver
			switch connection.Provider {
			case DriverPostgres:
				driver = &Postgres{}
			case DriverMySQL:
				driver = &MySQL{}
			case DriverSqlite:
				driver = &SQLite{}
				connection.URL = "file:../testdata/sqlite/lazysql.sqlite3?mode=ro"
			case DriverMSSQL:
				driver = &MSSQL{}
			default:
				t.Skip("unsupported fixture")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if err := driver.Connect(ctx, connection.URL); err != nil {
				t.Fatal(err)
			}
			defer func() {
				switch d := driver.(type) {
				case *Postgres:
					d.Connection.Close()
				case *MySQL:
					d.Connection.Close()
				case *SQLite:
					d.Connection.Close()
				case *MSSQL:
					d.Connection.Close()
				}
			}()
			loader := driver.(erd.Loader)
			schema, err := loader.GetERDSchema(ctx, connection.DBName)
			if err != nil {
				t.Fatal(err)
			}
			if len(schema.Tables) < 4 || len(schema.ForeignKeys) < 4 {
				t.Fatalf("incomplete fixture ERD: %d tables, %d FKs", len(schema.Tables), len(schema.ForeignKeys))
			}
			if _, err := erd.Mermaid(schema); err != nil {
				t.Fatal(err)
			}
		})
	}
}
