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
					_ = d.Connection.Close()
				case *MySQL:
					_ = d.Connection.Close()
				case *SQLite:
					_ = d.Connection.Close()
				case *MSSQL:
					_ = d.Connection.Close()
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
			for _, fk := range schema.ForeignKeys {
				cardinality, err := erd.Cardinality(schema, fk)
				if err != nil {
					t.Fatalf("cardinality for %s: %v", fk.Name, err)
				}
				if cardinality.SourceToTarget == erd.MultiplicityUnknown || cardinality.TargetToSource == erd.MultiplicityUnknown {
					t.Errorf("fixture FK %s has unknown cardinality: %+v", fk.Name, cardinality)
				}
				if fk.FromTable == "master_products" && fk.ToTable == "empresas" &&
					(cardinality.SourceToTarget != erd.MultiplicityZeroOrOne || cardinality.TargetToSource != erd.MultiplicityZeroOrMany) {
					t.Errorf("nullable FK in composite unique key should be 0..1 to empresas and 0..* back, got %+v", cardinality)
				}
			}
			if provider, ok := driver.(erd.NeighborhoodLoader); ok {
				for _, table := range schema.Tables {
					if table.Name != "master_products" {
						continue
					}
					neighborhood, err := provider.GetERDNeighborhood(ctx, connection.DBName, erd.TableRef{Schema: table.Schema, Name: table.Name})
					if err != nil {
						t.Fatalf("load master_products neighborhood: %v", err)
					}
					for _, fk := range neighborhood.ForeignKeys {
						cardinality, err := erd.Cardinality(neighborhood, fk)
						if err != nil {
							t.Fatalf("neighborhood cardinality for %s: %v", fk.Name, err)
						}
						if cardinality.SourceToTarget == erd.MultiplicityUnknown || cardinality.TargetToSource == erd.MultiplicityUnknown {
							t.Errorf("neighborhood FK %s has unknown cardinality: %+v", fk.Name, cardinality)
						}
						if fk.FromTable == "master_products" && fk.ToTable == "empresas" &&
							(cardinality.SourceToTarget != erd.MultiplicityZeroOrOne || cardinality.TargetToSource != erd.MultiplicityZeroOrMany) {
							t.Errorf("neighborhood nullable FK in composite unique key should be 0..1 to empresas and 0..* back, got %+v", cardinality)
						}
					}
					break
				}
			}
			if err := schema.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
