package erd

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mattn/go-runewidth"
)

const (
	defaultEntityWidth = 44
	defaultLayerGap    = 8
	defaultEntityGap   = 2
)

// LayoutOptions configures deterministic entity placement. MaxEntityWidth is
// measured in terminal cells; values below 16 use the default width.
type LayoutOptions struct {
	ShowColumns     bool
	ShowDataTypes   bool
	ShowNullability bool
	ShowKeyMarkers  bool
	MaxEntityWidth  int
	LayerGap        int
	EntityGap       int
}

// EntityPosition is a non-overlapping box in terminal-cell coordinates.
type EntityPosition struct {
	Table  Table
	Depth  int
	Side   int
	X      int
	Y      int
	Width  int
	Height int
}

// DiagramLayout stores the canvas bounds and entity coordinates.
type DiagramLayout struct {
	Width    int
	Height   int
	Entities []EntityPosition
}

// LayoutGraph lays the root in the middle, incoming branches to the left, and
// outgoing branches to the right. Each depth is stacked vertically in sorted
// table order, so layouts do not depend on map or catalog iteration order.
func LayoutGraph(graph Graph, options LayoutOptions) DiagramLayout {
	maxWidth := options.MaxEntityWidth
	if maxWidth < 16 {
		maxWidth = defaultEntityWidth
	}
	layerGap := options.LayerGap
	if layerGap < 1 {
		layerGap = defaultLayerGap
	}
	entityGap := options.EntityGap
	if entityGap < 1 {
		entityGap = defaultEntityGap
	}
	if len(graph.Entities) == 0 {
		return DiagramLayout{}
	}

	positions := make([]EntityPosition, 0, len(graph.Entities))
	left := make(map[int][]int)
	right := make(map[int][]int)
	rootIndex := -1
	maxDepth := 0
	for _, entity := range graph.Entities {
		width := entityWidth(entity.Table, options, maxWidth)
		height := entityHeight(entity.Table, options.ShowColumns)
		position := EntityPosition{Table: entity.Table, Depth: entity.Depth, Side: entity.Side, Width: width, Height: height}
		positions = append(positions, position)
		index := len(positions) - 1
		if entity.Depth == 0 && refKey(TableRef{Schema: entity.Table.Schema, Name: entity.Table.Name}) == refKey(graph.Root) {
			rootIndex = index
			continue
		}
		if entity.Depth > maxDepth {
			maxDepth = entity.Depth
		}
		if entity.Side < 0 {
			left[entity.Depth] = append(left[entity.Depth], index)
		} else {
			right[entity.Depth] = append(right[entity.Depth], index)
		}
	}
	if rootIndex < 0 {
		return DiagramLayout{}
	}
	less := func(indices []int) {
		sort.Slice(indices, func(i, j int) bool {
			a, b := positions[indices[i]].Table, positions[indices[j]].Table
			return refKey(TableRef{Schema: a.Schema, Name: a.Name}) < refKey(TableRef{Schema: b.Schema, Name: b.Name})
		})
	}
	for depth := 1; depth <= maxDepth; depth++ {
		less(left[depth])
		less(right[depth])
	}

	leftWidths, rightWidths := make([]int, maxDepth+1), make([]int, maxDepth+1)
	for depth := 1; depth <= maxDepth; depth++ {
		for _, index := range left[depth] {
			leftWidths[depth] = max(leftWidths[depth], positions[index].Width)
		}
		for _, index := range right[depth] {
			rightWidths[depth] = max(rightWidths[depth], positions[index].Width)
		}
	}
	root := positions[rootIndex]
	rootX := layerGap
	for depth := 1; depth <= maxDepth; depth++ {
		rootX += leftWidths[depth]
		if leftWidths[depth] > 0 {
			rootX += layerGap
		}
	}
	positions[rootIndex].X = rootX
	positions[rootIndex].Y = 0
	entityIndexes := make(map[string]int, len(positions))
	for index, position := range positions {
		entityIndexes[refKey(TableRef{Schema: position.Table.Schema, Name: position.Table.Name})] = index
	}
	for depth := 1; depth <= maxDepth; depth++ {
		if leftWidths[depth] > 0 {
			x := rootX - layerGap
			for prior := 1; prior < depth; prior++ {
				x -= leftWidths[prior]
				if leftWidths[prior] > 0 {
					x -= layerGap
				}
			}
			x -= leftWidths[depth]
			sortLayerByNeighborCenters(positions, left[depth], graph.Relationships, entityIndexes, depth)
			placeLayer(positions, left[depth], x, entityGap)
		}
	}
	x := rootX + root.Width + layerGap
	for depth := 1; depth <= maxDepth; depth++ {
		if rightWidths[depth] == 0 {
			continue
		}
		sortLayerByNeighborCenters(positions, right[depth], graph.Relationships, entityIndexes, depth)
		placeLayer(positions, right[depth], x, entityGap)
		x += rightWidths[depth] + layerGap
	}

	maxLayerHeight := entityHeight(root.Table, options.ShowColumns)
	for depth := 1; depth <= maxDepth; depth++ {
		maxLayerHeight = max(maxLayerHeight, layerHeight(positions, left[depth], entityGap))
		maxLayerHeight = max(maxLayerHeight, layerHeight(positions, right[depth], entityGap))
	}
	positions[rootIndex].Y = (maxLayerHeight - root.Height) / 2
	for depth := 1; depth <= maxDepth; depth++ {
		centerLayer(positions, left[depth], maxLayerHeight)
		centerLayer(positions, right[depth], maxLayerHeight)
	}

	layout := DiagramLayout{Entities: positions, Height: maxLayerHeight}
	for _, position := range positions {
		layout.Width = max(layout.Width, position.X+position.Width)
		layout.Height = max(layout.Height, position.Y+position.Height)
	}
	return layout
}

// sortLayerByNeighborCenters orders each layer around its connected entities
// in the preceding layer. Stable name order breaks ties deterministically.
func sortLayerByNeighborCenters(positions []EntityPosition, indices []int, relationships []ForeignKey, entityIndexes map[string]int, depth int) {
	centers := make(map[int]int, len(indices))
	for _, index := range indices {
		table := positions[index].Table
		key := refKey(TableRef{Schema: table.Schema, Name: table.Name})
		sum, count := 0, 0
		for _, fk := range relationships {
			from, fromOK := entityIndexes[refKey(TableRef{Schema: fk.FromSchema, Name: fk.FromTable})]
			to, toOK := entityIndexes[refKey(TableRef{Schema: fk.ToSchema, Name: fk.ToTable})]
			if !fromOK || !toOK {
				continue
			}
			neighbor := -1
			if refKey(TableRef{Schema: positions[from].Table.Schema, Name: positions[from].Table.Name}) == key && positions[to].Depth == depth-1 {
				neighbor = to
			} else if refKey(TableRef{Schema: positions[to].Table.Schema, Name: positions[to].Table.Name}) == key && positions[from].Depth == depth-1 {
				neighbor = from
			}
			if neighbor >= 0 {
				sum += positions[neighbor].Y + positions[neighbor].Height/2
				count++
			}
		}
		if count > 0 {
			centers[index] = sum / count
		} else {
			centers[index] = positions[index].Y
		}
	}
	sort.SliceStable(indices, func(i, j int) bool {
		left, right := indices[i], indices[j]
		if centers[left] != centers[right] {
			return centers[left] < centers[right]
		}
		a, b := positions[left].Table, positions[right].Table
		return refKey(TableRef{Schema: a.Schema, Name: a.Name}) < refKey(TableRef{Schema: b.Schema, Name: b.Name})
	})
}

func placeLayer(positions []EntityPosition, indices []int, x, gap int) {
	y := 0
	for _, index := range indices {
		positions[index].X = x
		positions[index].Y = y
		y += positions[index].Height + gap
	}
}

func layerHeight(positions []EntityPosition, indices []int, gap int) int {
	height := 0
	for _, index := range indices {
		height += positions[index].Height
	}
	if len(indices) > 1 {
		height += (len(indices) - 1) * gap
	}
	return height
}

func centerLayer(positions []EntityPosition, indices []int, height int) {
	layer := layerHeight(positions, indices, defaultEntityGap)
	if len(indices) == 0 {
		return
	}
	gap := positions[indices[0]].Y
	if len(indices) > 1 {
		gap = (positions[indices[1]].Y - positions[indices[0]].Y - positions[indices[0]].Height)
	}
	start := (height - layer) / 2
	for _, index := range indices {
		positions[index].Y = start
		start += positions[index].Height + gap
	}
}

func entityWidth(table Table, options LayoutOptions, maxWidth int) int {
	width := cellWidth(tableDisplayName(table))
	if options.ShowColumns {
		for _, column := range table.Columns {
			width = max(width, cellWidth(columnDisplay(column, table, options)))
		}
	} else if len(table.Columns) > 0 {
		width = max(width, cellWidth(fmt.Sprintf("… %d columns (folded)", len(table.Columns))))
	}
	return min(maxWidth, width+4)
}

func entityHeight(table Table, showColumns bool) int {
	if showColumns {
		return max(3, len(table.Columns)+2)
	}
	if len(table.Columns) > 0 {
		return 3
	}
	return 3
}

func tableDisplayName(table Table) string {
	if table.Schema == "" {
		return table.Name
	}
	return table.Schema + "." + table.Name
}

func columnDisplay(column Column, table Table, options LayoutOptions) string {
	markers := make([]string, 0, 2)
	if options.ShowKeyMarkers {
		for _, primary := range table.PrimaryKey {
			if primary == column.Name {
				markers = append(markers, "PK")
				break
			}
		}
		for _, key := range table.UniqueConstraints {
			for _, uniqueColumn := range key.Columns {
				if uniqueColumn == column.Name {
					markers = append(markers, "UQ")
					break
				}
			}
			if len(markers) > 0 && markers[len(markers)-1] == "UQ" {
				break
			}
		}
	}
	parts := make([]string, 0, 3)
	if len(markers) > 0 {
		parts = append(parts, strings.Join(markers, "/"))
	}
	parts = append(parts, column.Name)
	if options.ShowDataTypes {
		parts = append(parts, column.Type)
	}
	if options.ShowNullability {
		if column.Nullable {
			parts = append(parts, "NULL")
		} else {
			parts = append(parts, "NOT NULL")
		}
	}
	return strings.Join(parts, " ")
}

func cellWidth(text string) int { return runewidth.StringWidth(text) }
