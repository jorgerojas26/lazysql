package components

import (
	"fmt"
	"sort"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/commands"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

type ERDCanvasCallbacks struct {
	OnExpand func(erd.TableRef)
	OnExport func()
	OnClose  func()
}

// ERDCanvas draws entity boxes and FK connectors on a scrollable tview box.
type ERDCanvas struct {
	*tview.Box
	graph         erd.Graph
	layout        erd.DiagramLayout
	showCols      bool
	panX          int
	panY          int
	viewportReady bool
	selected      erd.TableRef
	callbacks     ERDCanvasCallbacks
	groupedFKs    map[string][]erd.ForeignKey
}

func NewERDCanvas(graph erd.Graph, callbacks ERDCanvasCallbacks) *ERDCanvas {
	canvas := &ERDCanvas{
		Box:       tview.NewBox().SetBorder(true).SetTitle(" ERD Diagram ").SetTitleAlign(tview.AlignLeft),
		showCols:  true,
		selected:  graph.Root,
		callbacks: callbacks,
	}
	canvas.SetBorderColor(app.Styles.PrimaryTextColor)
	canvas.SetBackgroundColor(app.Styles.PrimitiveBackgroundColor)
	canvas.SetInputCapture(canvas.captureInput)
	canvas.SetFocusFunc(func() { canvas.SetBorderColor(app.Styles.PrimaryTextColor) })
	canvas.SetBlurFunc(func() { canvas.SetBorderColor(app.Styles.SecondaryTextColor) })
	canvas.SetGraph(graph)
	return canvas
}

func (canvas *ERDCanvas) SetGraph(graph erd.Graph) {
	canvas.graph = graph
	if !canvas.hasEntity(canvas.selected) {
		canvas.selected = graph.Root
	}
	canvas.layout = erd.LayoutGraph(graph, erd.LayoutOptions{ShowColumns: canvas.showCols, MaxEntityWidth: 48})
	canvas.groupedFKs = groupGraphForeignKeys(graph.Relationships)
	if canvas.viewportReady {
		canvas.keepSelectedVisible()
	}
}

func (canvas *ERDCanvas) CurrentEntity() erd.TableRef { return canvas.selected }

func (canvas *ERDCanvas) ToggleColumns() {
	canvas.showCols = !canvas.showCols
	canvas.layout = erd.LayoutGraph(canvas.graph, erd.LayoutOptions{ShowColumns: canvas.showCols, MaxEntityWidth: 48})
	canvas.keepSelectedVisible()
}

func (canvas *ERDCanvas) Draw(screen tcell.Screen) {
	canvas.DrawForSubclass(screen, canvas)
	innerX, innerY, innerWidth, innerHeight := canvas.GetInnerRect()
	if innerWidth < 1 || innerHeight < 1 {
		return
	}
	if !canvas.viewportReady {
		canvas.viewportReady = true
		canvas.keepSelectedVisible()
		innerX, innerY, innerWidth, innerHeight = canvas.GetInnerRect()
	}
	clip := erdClip{X: innerX, Y: innerY, Width: innerWidth, Height: innerHeight}
	canvas.drawRelationships(screen, clip)
	for _, position := range canvas.layout.Entities {
		canvas.drawEntity(screen, clip, position)
	}
	canvas.clampPan()
}

type erdClip struct{ X, Y, Width, Height int }

func (canvas *ERDCanvas) drawEntity(screen tcell.Screen, clip erdClip, position erd.EntityPosition) {
	x, y := clip.X+position.X-canvas.panX, clip.Y+position.Y-canvas.panY
	if x+position.Width <= clip.X || x >= clip.X+clip.Width || y+position.Height <= clip.Y || y >= clip.Y+clip.Height {
		return
	}
	key := erd.TableRef{Schema: position.Table.Schema, Name: position.Table.Name}
	root := key == canvas.graph.Root
	selected := key == canvas.selected
	color := app.Styles.SecondaryTextColor
	if root {
		color = app.Styles.PrimaryTextColor
	}
	if selected {
		color = app.Styles.InverseTextColor
	}
	style := tcell.StyleDefault.Foreground(color).Background(app.Styles.PrimitiveBackgroundColor)
	write := func(dx, dy int, r rune) {
		canvas.setCell(screen, clip, x+dx, y+dy, r, style)
	}
	for dx := 0; dx < position.Width; dx++ {
		top, bottom := '─', '─'
		if dx == 0 {
			top, bottom = '┌', '└'
		} else if dx == position.Width-1 {
			top, bottom = '┐', '┘'
		}
		write(dx, 0, top)
		write(dx, position.Height-1, bottom)
	}
	for dy := 1; dy < position.Height-1; dy++ {
		write(0, dy, '│')
		write(position.Width-1, dy, '│')
	}
	canvas.drawString(screen, clip, x+1, y, position.Width-2, displayERDTableName(canvas.graph.Database, position.Table.Schema, position.Table.Name), style)

	if len(position.Table.Columns) == 0 {
		canvas.drawString(screen, clip, x+1, y+1, position.Width-2, "(no columns)", style)
		return
	}
	if !canvas.showCols {
		canvas.drawString(screen, clip, x+1, y+1, position.Width-2, fmt.Sprintf("… %d columns folded", len(position.Table.Columns)), style)
		return
	}
	fkColumns := canvas.fkColumns(position.Table)
	for index, column := range position.Table.Columns {
		row := index + 1
		if row >= position.Height-1 {
			break
		}
		markers := make([]string, 0, 2)
		if containsERDColumn(position.Table.PrimaryKey, column.Name) {
			markers = append(markers, "PK")
		}
		if fkColumns[column.Name] {
			markers = append(markers, "FK")
		}
		if isUniqueERDColumn(position.Table, column.Name) {
			markers = append(markers, "UQ")
		}
		nullability := "NULL"
		if !column.Nullable {
			nullability = "NOT NULL"
		}
		line := strings.TrimSpace(strings.Join(markers, "/") + " " + column.Name + "  " + column.Type + "  " + nullability)
		canvas.drawString(screen, clip, x+1, y+row, position.Width-2, line, style)
	}
}

func (canvas *ERDCanvas) drawRelationships(screen tcell.Screen, clip erdClip) {
	positions := make(map[string]erd.EntityPosition, len(canvas.layout.Entities))
	for _, position := range canvas.layout.Entities {
		positions[erdTableKey(position.Table.Schema, position.Table.Name)] = position
	}
	keys := make([]string, 0, len(canvas.groupedFKs))
	for key := range canvas.groupedFKs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	style := tcell.StyleDefault.Foreground(app.Styles.TertiaryTextColor).Background(app.Styles.PrimitiveBackgroundColor)
	for _, key := range keys {
		foreignKeys := canvas.groupedFKs[key]
		if len(foreignKeys) == 0 {
			continue
		}
		fk := foreignKeys[0]
		from, fromOK := positions[erdTableKey(fk.FromSchema, fk.FromTable)]
		to, toOK := positions[erdTableKey(fk.ToSchema, fk.ToTable)]
		if !fromOK || !toOK {
			continue
		}
		if from.Table.Schema == to.Table.Schema && from.Table.Name == to.Table.Name {
			canvas.drawSelfReference(screen, clip, from, style)
			continue
		}
		if from.X == to.X {
			canvas.drawSameLayerConnection(screen, clip, from, to, style)
			continue
		}
		canvas.drawConnection(screen, clip, from, to, style)
	}
}

func (canvas *ERDCanvas) drawConnection(screen tcell.Screen, clip erdClip, from, to erd.EntityPosition, style tcell.Style) {
	left, right := from, to
	forward := true
	if left.X > right.X {
		left, right = right, left
		forward = false
	}
	startX, endX := left.X+left.Width, right.X-1
	startY, endY := left.Y+left.Height/2, right.Y+right.Height/2
	channelX := startX + (endX-startX)/2
	for x := startX; x < channelX; x++ {
		canvas.setCell(screen, clip, clip.X+x-canvas.panX, clip.Y+startY-canvas.panY, '─', style)
	}
	if startY <= endY {
		for y := startY; y <= endY; y++ {
			glyph := '│'
			if y == startY && startY != endY {
				glyph = '┐'
			} else if y == endY && startY != endY {
				glyph = '└'
			} else if y == startY && startY == endY {
				glyph = '─'
			}
			canvas.setCell(screen, clip, clip.X+channelX-canvas.panX, clip.Y+y-canvas.panY, glyph, style)
		}
	} else {
		for y := endY; y <= startY; y++ {
			glyph := '│'
			if y == startY {
				glyph = '┘'
			} else if y == endY {
				glyph = '┌'
			}
			canvas.setCell(screen, clip, clip.X+channelX-canvas.panX, clip.Y+y-canvas.panY, glyph, style)
		}
	}
	for x := channelX + 1; x <= endX; x++ {
		glyph := '─'
		canvas.setCell(screen, clip, clip.X+x-canvas.panX, clip.Y+endY-canvas.panY, glyph, style)
	}
	targetX, targetY, targetGlyph := endX, endY, '▶'
	if !forward {
		targetX, targetY, targetGlyph = startX, startY, '◀'
	}
	canvas.setCell(screen, clip, clip.X+targetX-canvas.panX, clip.Y+targetY-canvas.panY, targetGlyph, style)
	if len(canvas.groupedFKs[erdTableKey(from.Table.Schema, from.Table.Name)+"\x00"+erdTableKey(to.Table.Schema, to.Table.Name)]) > 1 {
		canvas.setCell(screen, clip, clip.X+channelX-canvas.panX, clip.Y+(startY+endY)/2-canvas.panY, '×', style)
	}
}

func (canvas *ERDCanvas) drawSameLayerConnection(screen tcell.Screen, clip erdClip, from, to erd.EntityPosition, style tcell.Style) {
	startX := from.X + from.Width
	targetX := to.X + to.Width
	laneX := max(startX, targetX) + 3
	startY, endY := from.Y+from.Height/2, to.Y+to.Height/2
	for x := startX; x < laneX; x++ {
		canvas.setCell(screen, clip, clip.X+x-canvas.panX, clip.Y+startY-canvas.panY, '─', style)
	}
	for y := min(startY, endY); y <= max(startY, endY); y++ {
		glyph := '│'
		if y == startY && startY < endY {
			glyph = '┐'
		} else if y == startY && startY > endY {
			glyph = '┘'
		}
		canvas.setCell(screen, clip, clip.X+laneX-canvas.panX, clip.Y+y-canvas.panY, glyph, style)
	}
	for x := targetX; x < laneX; x++ {
		canvas.setCell(screen, clip, clip.X+x-canvas.panX, clip.Y+endY-canvas.panY, '─', style)
	}
	canvas.setCell(screen, clip, clip.X+targetX-canvas.panX, clip.Y+endY-canvas.panY, '◀', style)
}

func (canvas *ERDCanvas) drawSelfReference(screen tcell.Screen, clip erdClip, position erd.EntityPosition, style tcell.Style) {
	x, y := position.X+position.Width, position.Y+1
	for dx := 0; dx < 4; dx++ {
		canvas.setCell(screen, clip, clip.X+x+dx-canvas.panX, clip.Y+y-canvas.panY, '─', style)
	}
	canvas.setCell(screen, clip, clip.X+x+3-canvas.panX, clip.Y+y+1-canvas.panY, '│', style)
	canvas.setCell(screen, clip, clip.X+x+2-canvas.panX, clip.Y+y+2-canvas.panY, '└', style)
	canvas.setCell(screen, clip, clip.X+x+1-canvas.panX, clip.Y+y+2-canvas.panY, '◀', style)
}

func (canvas *ERDCanvas) drawString(screen tcell.Screen, clip erdClip, x, y, maxWidth int, value string, style tcell.Style) {
	cell := 0
	for _, r := range value {
		width := tview.TaggedStringWidth(string(r))
		if width < 1 {
			continue
		}
		if cell+width > maxWidth {
			break
		}
		if x+cell >= clip.X && x+cell+width <= clip.X+clip.Width && y >= clip.Y && y < clip.Y+clip.Height {
			screen.SetContent(x+cell, y, r, nil, style)
		}
		cell += width
	}
}

func (canvas *ERDCanvas) setCell(screen tcell.Screen, clip erdClip, x, y int, character rune, style tcell.Style) {
	if x < clip.X || x >= clip.X+clip.Width || y < clip.Y || y >= clip.Y+clip.Height {
		return
	}
	screen.SetContent(x, y, character, nil, style)
}

func (canvas *ERDCanvas) captureInput(event *tcell.EventKey) *tcell.EventKey {
	command := app.Keymaps.Group(app.ERDGroup).Resolve(event)
	switch command {
	case commands.ERDSelectPrevious:
		canvas.moveSelection(-1)
		return nil
	case commands.ERDSelectNext:
		canvas.moveSelection(1)
		return nil
	case commands.ERDExpand:
		if canvas.callbacks.OnExpand != nil {
			canvas.callbacks.OnExpand(canvas.selected)
		}
		return nil
	case commands.ERDPanUp:
		canvas.panY = max(0, canvas.panY-1)
	case commands.ERDPanDown:
		canvas.panY++
	case commands.ERDPanLeft:
		canvas.panX = max(0, canvas.panX-2)
	case commands.ERDPanRight:
		canvas.panX += 2
	case commands.ERDToggleColumns:
		canvas.ToggleColumns()
	case commands.ERDExportMermaid:
		if canvas.callbacks.OnExport != nil {
			canvas.callbacks.OnExport()
		}
		return nil
	case commands.ERDClose:
		if canvas.callbacks.OnClose != nil {
			canvas.callbacks.OnClose()
		}
		return nil
	default:
		return event
	}
	canvas.clampPan()
	return nil
}

func (canvas *ERDCanvas) moveSelection(delta int) {
	if len(canvas.graph.Entities) == 0 {
		return
	}
	index := 0
	for i, entity := range canvas.graph.Entities {
		if entity.Table.Schema == canvas.selected.Schema && entity.Table.Name == canvas.selected.Name {
			index = i
			break
		}
	}
	index = (index + delta + len(canvas.graph.Entities)) % len(canvas.graph.Entities)
	entity := canvas.graph.Entities[index].Table
	canvas.selected = erd.TableRef{Schema: entity.Schema, Name: entity.Name}
	canvas.keepSelectedVisible()
}

func (canvas *ERDCanvas) keepSelectedVisible() {
	for _, position := range canvas.layout.Entities {
		if position.Table.Schema != canvas.selected.Schema || position.Table.Name != canvas.selected.Name {
			continue
		}
		_, _, width, height := canvas.GetInnerRect()
		if width <= 0 || height <= 0 {
			return
		}
		if position.X < canvas.panX {
			canvas.panX = position.X
		} else if position.X+position.Width > canvas.panX+width {
			canvas.panX = position.X + position.Width - width
		}
		if position.Y < canvas.panY {
			canvas.panY = position.Y
		} else if position.Y+position.Height > canvas.panY+height {
			canvas.panY = position.Y + position.Height - height
		}
		canvas.clampPan()
		return
	}
}

func (canvas *ERDCanvas) clampPan() {
	_, _, width, height := canvas.GetInnerRect()
	canvas.panX = max(0, min(canvas.panX, canvas.layout.Width-width))
	canvas.panY = max(0, min(canvas.panY, canvas.layout.Height-height))
}

func (canvas *ERDCanvas) hasEntity(ref erd.TableRef) bool {
	for _, entity := range canvas.graph.Entities {
		if entity.Table.Schema == ref.Schema && entity.Table.Name == ref.Name {
			return true
		}
	}
	return false
}

func (canvas *ERDCanvas) fkColumns(table erd.Table) map[string]bool {
	result := make(map[string]bool)
	for _, fk := range canvas.graph.Relationships {
		if fk.FromSchema == table.Schema && fk.FromTable == table.Name {
			for _, pair := range fk.Pairs {
				result[pair.From] = true
			}
		}
	}
	return result
}

func groupGraphForeignKeys(keys []erd.ForeignKey) map[string][]erd.ForeignKey {
	result := make(map[string][]erd.ForeignKey)
	for _, key := range keys {
		group := erdTableKey(key.FromSchema, key.FromTable) + "\x00" + erdTableKey(key.ToSchema, key.ToTable)
		result[group] = append(result[group], key)
	}
	return result
}

func erdTableKey(schema, name string) string { return schema + "\x00" + name }

func containsERDColumn(columns []string, name string) bool {
	for _, column := range columns {
		if column == name {
			return true
		}
	}
	return false
}

func isUniqueERDColumn(table erd.Table, name string) bool {
	for _, constraint := range table.UniqueConstraints {
		if containsERDColumn(constraint.Columns, name) {
			return true
		}
	}
	return false
}
