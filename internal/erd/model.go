package erd

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Schema is a database catalog snapshot. Names are kept exactly as returned
// by the database; Mermaid identifiers are assigned only while rendering.
type Schema struct {
	Database    string
	Tables      []Table
	ForeignKeys []ForeignKey
}

type Table struct {
	Schema     string
	Name       string
	Columns    []Column
	PrimaryKey []string
}

type Column struct {
	Name     string
	Type     string
	Nullable bool
}

type ForeignKey struct {
	Name       string
	FromSchema string
	FromTable  string
	ToSchema   string
	ToTable    string
	// Pairs are in constraint order, including composite constraints.
	Pairs []ColumnPair
}

type ColumnPair struct {
	From string
	To   string
}

// Loader is an optional driver capability. The existing Driver contract is
// intentionally unchanged.
type Loader interface {
	GetERDSchema(ctx context.Context, database string) (Schema, error)
}

func (s Schema) Validate() error {
	seen := map[string]Table{}
	for _, t := range s.Tables {
		if t.Name == "" {
			return errors.New("ERD table has no name")
		}
		key := t.Schema + "\x00" + t.Name
		if _, ok := seen[key]; ok {
			return fmt.Errorf("duplicate ERD table %q", t.Name)
		}
		seen[key] = t
		cols := map[string]bool{}
		for _, c := range t.Columns {
			if c.Name == "" || cols[c.Name] {
				return fmt.Errorf("invalid or duplicate column in %q", t.Name)
			}
			cols[c.Name] = true
		}
		for _, pk := range t.PrimaryKey {
			if !cols[pk] {
				return fmt.Errorf("missing primary-key column %q", pk)
			}
		}
	}
	for _, fk := range s.ForeignKeys {
		from, fromOK := seen[fk.FromSchema+"\x00"+fk.FromTable]
		to, toOK := seen[fk.ToSchema+"\x00"+fk.ToTable]
		if !fromOK || !toOK || len(fk.Pairs) == 0 {
			return fmt.Errorf("incomplete foreign key %q", fk.Name)
		}
		for _, pair := range fk.Pairs {
			if !hasColumn(from, pair.From) || !hasColumn(to, pair.To) {
				return fmt.Errorf("incomplete foreign key %q", fk.Name)
			}
		}
	}
	return nil
}

func hasColumn(t Table, name string) bool {
	for _, col := range t.Columns {
		if col.Name == name {
			return true
		}
	}
	return false
}

func Qualified(schema, name string) string {
	if strings.TrimSpace(schema) == "" {
		return name
	}
	return schema + "." + name
}
