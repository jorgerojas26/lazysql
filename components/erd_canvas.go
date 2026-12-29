package components

import (
	"fmt"
	"sort"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/commands"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

type ERDCanvasCallbacks struct {
	OnExpand                func(erd.TableRef)
	OnExport                func()
	OnDetails               func(erd.TableRef)
	OnHelp                  func()
	OnClose                 func()
	OnDisplayOptionsChanged func(showDataTypes, showNullability bool)
}

// ERDCanvas draws entity boxes and FK connectors on a scrollable tview box.
type ERDCanvas struct {
	*tview.Box
	graph              erd.Graph
	layout             erd.DiagramLayout
	showCols           bool
	showDataTypes      bool
	showNullability    bool
	showKeyMarkers     bool
	panX               int
	panY               int
	viewportReady      bool
	selected           erd.TableRef
	callbacks          ERDCanvasCallbacks
	groupedFKs         map[string][]erd.ForeignKey
	groupedFKKeys      []string
	fkColumnsByTable   map[string]map[string]bool
	relationshipSchema erd.Schema
	positionsByTable   map[string]erd.EntityPosition
	layoutWidth        int
	placeholder        string
}

func NewERDCanvas(graph erd.Graph, settings app.ERDSettings, callbacks ERDCanvasCallbacks) *ERDCanvas {
	canvas := &ERDCanvas{
		Box:             tview.NewBox().SetBorder(true).SetTitle(" ERD Diagram ").SetTitleAlign(tview.AlignLeft),
		showCols:        true,
		showDataTypes:   settings.ShowDataTypes,
		showNullability: settings.ShowNullability,
		showKeyMarkers:  settings.ShowKeyMarkers,
		selected:        graph.Root,
		callbacks:       callbacks,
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
	canvas.groupedFKs = groupGraphForeignKeys(graph.Relationships)
	canvas.groupedFKKeys = sortedForeignKeyGroupKeys(canvas.groupedFKs)
	canvas.fkColumnsByTable = buildFKColumnsByTable(graph.Relationships)
	schema := erd.Schema{Database: graph.Database, ForeignKeys: append([]erd.ForeignKey(nil), graph.Relationships...)}
	for _, entity := range graph.Entities {
		schema.Tables = append(schema.Tables, entity.Table)
	}
	canvas.relationshipSchema = schema
	canvas.rebuildLayout()
	if canvas.viewportReady {
		canvas.keepSelectedVisible()
	}
}

func (canvas *ERDCanvas) maxEntityWidth() int {
	_, _, width, _ := canvas.GetInnerRect()
	if width <= 0 {
		return 48
	}
	return max(16, min(48, width-6))
}

func (canvas *ERDCanvas) rebuildLayout() {
	canvas.layout = erd.LayoutGraph(canvas.graph, erd.LayoutOptions{
		ShowColumns: canvas.showCols, ShowDataTypes: canvas.showDataTypes,
		ShowNullability: canvas.showNullability, ShowKeyMarkers: canvas.showKeyMarkers,
		MaxEntityWidth: canvas.maxEntityWidth(),
	})
	canvas.positionsByTable = make(map[string]erd.EntityPosition, len(canvas.layout.Entities))
	for _, position := range canvas.layout.Entities {
		canvas.positionsByTable[erdTableKey(position.Table.Schema, position.Table.Name)] = position
	}
	canvas.reserveSelfReferenceSpace()
}

// Self-reference connectors are routed just outside the entity box. Include
// that space in the scrollable canvas so the loop remains visible at edges.
func (canvas *ERDCanvas) reserveSelfReferenceSpace() {
	for _, fk := range canvas.graph.Relationships {
		if fk.FromSchema != fk.ToSchema || fk.FromTable != fk.ToTable {
			continue
		}
		for _, position := range canvas.layout.Entities {
			if position.Table.Schema != fk.FromSchema || position.Table.Name != fk.FromTable {
				continue
			}
			canvas.layout.Width = max(canvas.layout.Width, position.X+position.Width+4)
			canvas.layout.Height = max(canvas.layout.Height, position.Y+position.Height+2)
			break
		}
	}
}

func (canvas *ERDCanvas) SetPlaceholder(text string) { canvas.placeholder = text }

func (canvas *ERDCanvas) CurrentEntity() erd.TableRef { return canvas.selected }

func (canvas *ERDCanvas) SelectEntity(ref erd.TableRef) {
	if canvas.hasEntity(ref) {
		canvas.selected = ref
		canvas.keepSelectedVisible()
	}
}

func (canvas *ERDCanvas) ToggleColumns() {
	canvas.showCols = !canvas.showCols
	canvas.rebuildLayout()
	canvas.keepSelectedVisible()
}

func (canvas *ERDCanvas) ToggleDataTypes() {
	canvas.showDataTypes = !canvas.showDataTypes
	canvas.rebuildLayout()
	canvas.keepSelectedVisible()
	canvas.notifyDisplayOptionsChanged()
}

func (canvas *ERDCanvas) ToggleNullability() {
	canvas.showNullability = !canvas.showNullability
	canvas.rebuildLayout()
	canvas.keepSelectedVisible()
	canvas.notifyDisplayOptionsChanged()
}

func (canvas *ERDCanvas) notifyDisplayOptionsChanged() {
	if canvas.callbacks.OnDisplayOptionsChanged != nil {
		canvas.callbacks.OnDisplayOptionsChanged(canvas.showDataTypes, canvas.showNullability)
	}
}

func (canvas *ERDCanvas) Draw(screen tcell.Screen) {
	canvas.DrawForSubclass(screen, canvas)
	innerX, innerY, innerWidth, innerHeight := canvas.GetInnerRect()
	if innerWidth < 1 || innerHeight < 1 {
		return
	}
	if innerWidth != canvas.layoutWidth {
		canvas.layoutWidth = innerWidth
		canvas.rebuildLayout()
		innerX, innerY, innerWidth, innerHeight = canvas.GetInnerRect()
	}
	if !canvas.viewportReady {
		canvas.viewportReady = true
		canvas.keepSelectedVisible()
		innerX, innerY, innerWidth, innerHeight = canvas.GetInnerRect()
	}
	clip := erdClip{X: innerX, Y: innerY, Width: innerWidth, Height: innerHeight}
	if len(canvas.layout.Entities) == 0 && canvas.placeholder != "" {
		canvas.drawPlaceholder(screen, clip)
		return
	}
	canvas.drawRelationships(screen, clip)
	for _, position := range canvas.layout.Entities {
		canvas.drawEntity(screen, clip, position)
	}
	canvas.clampPan()
}

type erdClip struct{ X, Y, Width, Height int }

func (canvas *ERDCanvas) drawPlaceholder(screen tcell.Screen, clip erdClip) {
	lines := strings.Split(canvas.placeholder, "\n")
	style := tcell.StyleDefault.Foreground(app.Styles.SecondaryTextColor).Background(app.Styles.PrimitiveBackgroundColor)
	startY := clip.Y + max((clip.Height-len(lines))/2, 0)
	for index, line := range lines {
		x := clip.X + max((clip.Width-runewidth.StringWidth(line))/2, 0)
		canvas.drawString(screen, clip, x, startY+index, clip.Width, line, style)
	}
}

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
		switch dx {
		case 0:
			top, bottom = '┌', '└'
		case position.Width - 1:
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
	fkColumns := canvas.fkColumnsByTable[erdTableKey(position.Table.Schema, position.Table.Name)]
	for index, column := range position.Table.Columns {
		row := index + 1
		if row >= position.Height-1 {
			break
		}
		parts := make([]string, 0, 5)
		if canvas.showKeyMarkers {
			if containsERDColumn(position.Table.PrimaryKey, column.Name) {
				parts = append(parts, "PK")
			}
			if fkColumns[column.Name] {
				parts = append(parts, "FK")
			}
			if isUniqueERDColumn(position.Table, column.Name) {
				parts = append(parts, "UQ")
			}
		}
		parts = append(parts, column.Name)
		if canvas.showDataTypes {
			parts = append(parts, column.Type)
		}
		if canvas.showNullability {
			if column.Nullable {
				parts = append(parts, "NULL")
			} else {
				parts = append(parts, "NOT NULL")
			}
		}
		line := strings.TrimSpace(strings.Join(parts, "  "))
		canvas.drawString(screen, clip, x+1, y+row, position.Width-2, line, style)
	}
}

func (canvas *ERDCanvas) drawRelationships(screen tcell.Screen, clip erdClip) {
	positions := canvas.positionsByTable
	schema := canvas.relationshipSchema
	style := tcell.StyleDefault.Foreground(app.Styles.TertiaryTextColor).Background(app.Styles.PrimitiveBackgroundColor)
	for _, key := range canvas.groupedFKKeys {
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
		var cardinality *erd.RelationshipCardinality
		if len(foreignKeys) == 1 {
			if value, err := erd.Cardinality(schema, fk); err == nil {
				cardinality = &value
			}
		}
		if from.Table.Schema == to.Table.Schema && from.Table.Name == to.Table.Name {
			canvas.drawSelfReference(screen, clip, from, cardinality, len(foreignKeys), style)
			continue
		}
		if from.X == to.X {
			canvas.drawSameLayerConnection(screen, clip, from, to, cardinality, len(foreignKeys), style)
			continue
		}
		canvas.drawConnection(screen, clip, from, to, cardinality, len(foreignKeys), style)
	}
}

func (canvas *ERDCanvas) drawConnection(screen tcell.Screen, clip erdClip, from, to erd.EntityPosition, cardinality *erd.RelationshipCardinality, count int, style tcell.Style) {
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
			switch y {
			case startY:
				glyph = '┘'
			case endY:
				glyph = '┌'
			}
			canvas.setCell(screen, clip, clip.X+channelX-canvas.panX, clip.Y+y-canvas.panY, glyph, style)
		}
	}
	for x := channelX + 1; x <= endX; x++ {
		glyph := '─'
		canvas.setCell(screen, clip, clip.X+x-canvas.panX, clip.Y+endY-canvas.panY, glyph, style)
	}
	leftMarker, rightMarker := rune(0), rune(0)
	if count > 1 {
		leftMarker, rightMarker = '×', '×'
	} else if cardinality != nil {
		// At the source endpoint, show how many source rows can point to one
		// target. The target endpoint shows how many targets each source can point to.
		leftValue, rightValue := cardinality.TargetToSource, cardinality.SourceToTarget
		if !forward {
			leftValue, rightValue = rightValue, leftValue
		}
		leftMarker, rightMarker = cardinalityMarker(leftValue), cardinalityMarker(rightValue)
	}
	if leftMarker != 0 {
		canvas.setCell(screen, clip, clip.X+startX-canvas.panX, clip.Y+startY-canvas.panY, leftMarker, style)
	}
	if rightMarker != 0 {
		canvas.setCell(screen, clip, clip.X+endX-canvas.panX, clip.Y+endY-canvas.panY, rightMarker, style)
	}
	if forward {
		canvas.setCell(screen, clip, clip.X+endX-1-canvas.panX, clip.Y+endY-canvas.panY, '▶', style)
	} else {
		canvas.setCell(screen, clip, clip.X+startX+1-canvas.panX, clip.Y+startY-canvas.panY, '◀', style)
	}
}

func (canvas *ERDCanvas) drawSameLayerConnection(screen tcell.Screen, clip erdClip, from, to erd.EntityPosition, cardinality *erd.RelationshipCardinality, count int, style tcell.Style) {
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
	leftMarker, rightMarker := rune(0), rune(0)
	if count > 1 {
		leftMarker, rightMarker = '×', '×'
	} else if cardinality != nil {
		leftMarker = cardinalityMarker(cardinality.TargetToSource)
		rightMarker = cardinalityMarker(cardinality.SourceToTarget)
	}
	if leftMarker != 0 {
		canvas.setCell(screen, clip, clip.X+startX-canvas.panX, clip.Y+startY-canvas.panY, leftMarker, style)
	}
	if rightMarker != 0 {
		canvas.setCell(screen, clip, clip.X+targetX-canvas.panX, clip.Y+endY-canvas.panY, rightMarker, style)
	}
	canvas.setCell(screen, clip, clip.X+laneX-1-canvas.panX, clip.Y+endY-canvas.panY, '◀', style)
}

func (canvas *ERDCanvas) drawSelfReference(screen tcell.Screen, clip erdClip, position erd.EntityPosition, cardinality *erd.RelationshipCardinality, count int, style tcell.Style) {
	x, y := position.X+position.Width, position.Y+1
	for dx := 0; dx < 4; dx++ {
		canvas.setCell(screen, clip, clip.X+x+dx-canvas.panX, clip.Y+y-canvas.panY, '─', style)
	}
	canvas.setCell(screen, clip, clip.X+x+3-canvas.panX, clip.Y+y+1-canvas.panY, '│', style)
	canvas.setCell(screen, clip, clip.X+x+3-canvas.panX, clip.Y+y+2-canvas.panY, '┘', style)
	canvas.setCell(screen, clip, clip.X+x+2-canvas.panX, clip.Y+y+2-canvas.panY, '◀', style)
	if count > 1 {
		canvas.setCell(screen, clip, clip.X+x+1-canvas.panX, clip.Y+y+1-canvas.panY, '×', style)
	} else if cardinality != nil {
		canvas.setCell(screen, clip, clip.X+x-canvas.panX, clip.Y+y-canvas.panY, cardinalityMarker(cardinality.TargetToSource), style)
		canvas.setCell(screen, clip, clip.X+x+1-canvas.panX, clip.Y+y-canvas.panY, cardinalityMarker(cardinality.SourceToTarget), style)
	}
}

func cardinalityMarker(value erd.Multiplicity) rune {
	switch value {
	case erd.MultiplicityExactlyOne:
		return '1'
	case erd.MultiplicityZeroOrOne:
		return 'o'
	case erd.MultiplicityZeroOrMany:
		return '*'
	case erd.MultiplicityOneOrMany:
		return '+'
	default:
		return '?'
	}
}

func (canvas *ERDCanvas) drawString(screen tcell.Screen, clip erdClip, x, y, maxWidth int, value string, style tcell.Style) {
	if maxWidth <= 0 || y < clip.Y || y >= clip.Y+clip.Height {
		return
	}
	value = runewidth.Truncate(value, maxWidth, "…")
	cell := 0
	for _, r := range value {
		width := runewidth.RuneWidth(r)
		if width <= 0 {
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
	if event.Key() == tcell.KeyRune && event.Rune() == 'q' {
		if canvas.callbacks.OnClose != nil {
			canvas.callbacks.OnClose()
		}
		return nil
	}
	if app.Keymaps.Group(app.HomeGroup).Resolve(event) == commands.HelpPopup {
		if canvas.callbacks.OnHelp != nil {
			canvas.callbacks.OnHelp()
		}
		return nil
	}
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
	case commands.ERDDetails:
		if canvas.callbacks.OnDetails != nil {
			canvas.callbacks.OnDetails(canvas.selected)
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
	case commands.ERDToggleDataTypes:
		canvas.ToggleDataTypes()
	case commands.ERDToggleNullability:
		canvas.ToggleNullability()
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
	refs := make([]erd.TableRef, 0, len(canvas.layout.Entities))
	for _, position := range canvas.layout.Entities {
		refs = append(refs, erd.TableRef{Schema: position.Table.Schema, Name: position.Table.Name})
	}
	if len(refs) == 0 {
		for _, entity := range canvas.graph.Entities {
			refs = append(refs, erd.TableRef{Schema: entity.Table.Schema, Name: entity.Table.Name})
		}
	}
	if len(refs) == 0 {
		return
	}
	sort.SliceStable(refs, func(i, j int) bool {
		a := canvas.positionsByTable[erdTableKey(refs[i].Schema, refs[i].Name)]
		b := canvas.positionsByTable[erdTableKey(refs[j].Schema, refs[j].Name)]
		if a.Y != b.Y {
			return a.Y < b.Y
		}
		if a.X != b.X {
			return a.X < b.X
		}
		return erdTableKey(refs[i].Schema, refs[i].Name) < erdTableKey(refs[j].Schema, refs[j].Name)
	})
	index := 0
	for i, ref := range refs {
		if ref.Schema == canvas.selected.Schema && ref.Name == canvas.selected.Name {
			index = i
			break
		}
	}
	index = (index + delta + len(refs)) % len(refs)
	canvas.selected = refs[index]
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

func buildFKColumnsByTable(keys []erd.ForeignKey) map[string]map[string]bool {
	result := make(map[string]map[string]bool)
	for _, fk := range keys {
		tableKey := erdTableKey(fk.FromSchema, fk.FromTable)
		columns := result[tableKey]
		if columns == nil {
			columns = make(map[string]bool)
			result[tableKey] = columns
		}
		for _, pair := range fk.Pairs {
			columns[pair.From] = true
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

func sortedForeignKeyGroupKeys(grouped map[string][]erd.ForeignKey) []string {
	keys := make([]string, 0, len(grouped))
	for key := range grouped {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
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
