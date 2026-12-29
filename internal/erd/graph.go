package erd

import (
	"fmt"
	"sort"
	"strings"
)

// GraphEntity is one table in a relationship graph. Depth is its shortest
// declared-FK distance from Graph.Root.
type GraphEntity struct {
	Table Table
	Depth int
	Side  int
}

// Graph is a bounded relationship neighborhood for one selected table.
type Graph struct {
	Database      string
	Root          TableRef
	Depth         int
	Entities      []GraphEntity
	Relationships []ForeignKey
}

// RelationshipCardinality reports cardinality at both ends of a declared FK.
// SourceToTarget is the number of referenced target rows for each source row;
// TargetToSource is the number of source rows for each target row.
type RelationshipCardinality struct {
	SourceToTarget Multiplicity
	TargetToSource Multiplicity
}

// Multiplicity is the schema-provable number of related rows at one end.
type Multiplicity string

const (
	MultiplicityExactlyOne Multiplicity = "1"
	MultiplicityZeroOrOne  Multiplicity = "0..1"
	MultiplicityZeroOrMany Multiplicity = "0..*"
	MultiplicityOneOrMany  Multiplicity = "1..*"
	MultiplicityUnknown    Multiplicity = "unknown"
)

// BuildGraph selects entities and declared relationships up to maxDepth from
// root. The search treats FK edges as traversable in either direction.
func BuildGraph(schema Schema, root TableRef, maxDepth int) (Graph, error) {
	if maxDepth < 0 {
		return Graph{}, fmt.Errorf("ERD graph depth cannot be negative")
	}
	if err := schema.Validate(); err != nil {
		return Graph{}, err
	}
	rootKey := refKey(root)
	byKey := make(map[string]Table, len(schema.Tables))
	for _, table := range schema.Tables {
		byKey[refKey(TableRef{Schema: table.Schema, Name: table.Name})] = table
	}
	if _, ok := byKey[rootKey]; !ok {
		return Graph{}, fmt.Errorf("table %s was not found in database metadata", Qualified(root.Schema, root.Name))
	}
	depths := map[string]int{rootKey: 0}
	sides := map[string]int{rootKey: 0}
	frontier := []string{rootKey}
	for depth := 1; depth <= maxDepth && len(frontier) > 0; depth++ {
		next := make([]string, 0)
		for _, key := range frontier {
			for _, fk := range schema.ForeignKeys {
				from := refKey(TableRef{Schema: fk.FromSchema, Name: fk.FromTable})
				to := refKey(TableRef{Schema: fk.ToSchema, Name: fk.ToTable})
				var neighbor string
				direction := 1
				switch key {
				case from:
					neighbor = to
				case to:
					neighbor = from
					direction = -1
				default:
					continue
				}
				if _, exists := depths[neighbor]; exists {
					continue
				}
				depths[neighbor] = depth
				if sides[key] == 0 {
					sides[neighbor] = direction
				} else {
					sides[neighbor] = sides[key]
				}
				next = append(next, neighbor)
			}
		}
		sort.Strings(next)
		frontier = uniqueStrings(next)
	}

	graph := Graph{Database: schema.Database, Root: root, Depth: maxDepth}
	keys := make([]string, 0, len(depths))
	for key := range depths {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		graph.Entities = append(graph.Entities, GraphEntity{Table: byKey[key], Depth: depths[key], Side: sides[key]})
	}
	for _, fk := range schema.ForeignKeys {
		if _, fromOK := depths[refKey(TableRef{Schema: fk.FromSchema, Name: fk.FromTable})]; !fromOK {
			continue
		}
		if _, toOK := depths[refKey(TableRef{Schema: fk.ToSchema, Name: fk.ToTable})]; toOK {
			graph.Relationships = append(graph.Relationships, fk)
		}
	}
	sort.Slice(graph.Relationships, func(i, j int) bool {
		return foreignKeySort(graph.Relationships[i]) < foreignKeySort(graph.Relationships[j])
	})
	return graph, nil
}

// MergeSchemas combines metadata returned by incremental neighborhood loads.
// Newer table metadata replaces older metadata for the same schema/table.
func MergeSchemas(base, additional Schema) (Schema, error) {
	if base.Database != "" && additional.Database != "" && base.Database != additional.Database {
		return Schema{}, fmt.Errorf("cannot merge ERD metadata from different databases")
	}
	result := Schema{Database: base.Database}
	if result.Database == "" {
		result.Database = additional.Database
	}
	tables := make(map[string]Table, len(base.Tables)+len(additional.Tables))
	for _, table := range base.Tables {
		tables[refKey(TableRef{Schema: table.Schema, Name: table.Name})] = table
	}
	for _, table := range additional.Tables {
		tables[refKey(TableRef{Schema: table.Schema, Name: table.Name})] = table
	}
	keys := make([]string, 0, len(tables))
	for key := range tables {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		result.Tables = append(result.Tables, tables[key])
	}

	foreignKeys := make(map[string]ForeignKey, len(base.ForeignKeys)+len(additional.ForeignKeys))
	for _, fk := range append(append([]ForeignKey(nil), base.ForeignKeys...), additional.ForeignKeys...) {
		foreignKeys[foreignKeyKey(fk)] = fk
	}
	keys = keys[:0]
	for key := range foreignKeys {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		result.ForeignKeys = append(result.ForeignKeys, foreignKeys[key])
	}
	if err := result.Validate(); err != nil {
		return Schema{}, err
	}
	return result, nil
}

// Cardinality returns only multiplicities supported by declared metadata.
// A non-null FK source tuple references exactly one target; nullable tuples
// may reference zero or one. A unique source tuple proves at most one source
// per target, but an FK cannot prove that any target has a related source row.
func Cardinality(schema Schema, fk ForeignKey) (RelationshipCardinality, error) {
	unknown := RelationshipCardinality{SourceToTarget: MultiplicityUnknown, TargetToSource: MultiplicityUnknown}
	source := findTable(schema.Tables, fk.FromSchema, fk.FromTable)
	target := findTable(schema.Tables, fk.ToSchema, fk.ToTable)
	if source.Name == "" || target.Name == "" || len(fk.Pairs) == 0 {
		return unknown, nil
	}
	columns := make([]string, len(fk.Pairs))
	optional := false
	completeNullability := true
	completePairs := true
	seenFrom, seenTo := make(map[string]bool, len(fk.Pairs)), make(map[string]bool, len(fk.Pairs))
	for i, pair := range fk.Pairs {
		if pair.From == "" || pair.To == "" || seenFrom[pair.From] || seenTo[pair.To] || !hasColumn(target, pair.To) {
			completePairs = false
		}
		seenFrom[pair.From], seenTo[pair.To] = true, true
		columns[i] = pair.From
		found := false
		for _, column := range source.Columns {
			if column.Name == pair.From {
				found = true
				if !column.NullabilityKnown {
					completeNullability = false
				}
				if column.Nullable {
					optional = true
				}
				break
			}
		}
		if !found {
			completeNullability = false
			completePairs = false
		}
	}
	if !completePairs {
		return unknown, nil
	}
	if completeNullability {
		if optional {
			unknown.SourceToTarget = MultiplicityZeroOrOne
		} else {
			unknown.SourceToTarget = MultiplicityExactlyOne
		}
	}
	uniqueSourceTuple := sameColumns(source.PrimaryKey, columns)
	for _, key := range source.UniqueConstraints {
		if sameColumns(key.Columns, columns) {
			uniqueSourceTuple = true
			break
		}
	}
	if uniqueSourceTuple {
		unknown.TargetToSource = MultiplicityZeroOrOne
	} else if source.KeysKnown {
		unknown.TargetToSource = MultiplicityZeroOrMany
	}
	return unknown, nil
}

func refKey(ref TableRef) string { return ref.Schema + "\x00" + ref.Name }

func foreignKeyKey(fk ForeignKey) string {
	var key strings.Builder
	fmt.Fprintf(&key, "%s\x00%s\x00%s\x00%s\x00%s", fk.FromSchema, fk.FromTable, fk.Name, fk.ToSchema, fk.ToTable)
	for _, pair := range fk.Pairs {
		fmt.Fprintf(&key, "\x00%s\x00%s", pair.From, pair.To)
	}
	return key.String()
}

func uniqueStrings(values []string) []string {
	if len(values) < 2 {
		return values
	}
	result := values[:1]
	for _, value := range values[1:] {
		if value != result[len(result)-1] {
			result = append(result, value)
		}
	}
	return result
}

func sameColumns(a, b []string) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	set := make(map[string]int, len(a))
	for _, column := range a {
		set[column]++
	}
	for _, column := range b {
		set[column]--
	}
	for _, count := range set {
		if count != 0 {
			return false
		}
	}
	return true
}
