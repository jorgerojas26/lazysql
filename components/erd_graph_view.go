package components

import (
	"context"
	"fmt"

	"github.com/rivo/tview"

	"github.com/jorgerojas26/lazysql/app"
	"github.com/jorgerojas26/lazysql/commands"
	"github.com/jorgerojas26/lazysql/drivers"
	"github.com/jorgerojas26/lazysql/internal/erd"
)

type erdGraphView struct {
	home         *Home
	database     string
	schema       erd.Schema
	graph        erd.Graph
	canvas       *ERDCanvas
	page         *tview.Flex
	footer       *tview.TextView
	ctx          context.Context
	cancel       context.CancelFunc
	loadCancel   context.CancelFunc
	exportCancel context.CancelFunc
	loading      bool
}

func newERDGraphView(ctx context.Context, home *Home, database string, schema erd.Schema, graph erd.Graph, cancel context.CancelFunc) *erdGraphView {
	view := &erdGraphView{home: home, database: database, schema: schema, graph: graph, ctx: ctx, cancel: cancel}
	view.canvas = NewERDCanvas(graph, app.App.ERDSettings(), ERDCanvasCallbacks{
		OnExpand:                view.expand,
		OnExport:                view.openExportDialog,
		OnDetails:               view.openDetails,
		OnHelp:                  view.showHelp,
		OnClose:                 view.close,
		OnDisplayOptionsChanged: view.displayOptionsChanged,
	})
	view.loading = true
	view.footer = tview.NewTextView().SetTextColor(app.Styles.SecondaryTextColor)
	view.updateFooter("Loading relationships…")
	view.page = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(view.canvas, 0, 1, true).
		AddItem(view.footer, 3, 0, false)
	view.page.SetBorder(true).SetTitle("ERD · " + database + " · " + displayERDTableName(database, graph.Root.Schema, graph.Root.Name))
	return view
}

func (view *erdGraphView) setLoading(status string) {
	if len(view.graph.Entities) == 0 {
		view.canvas.SetPlaceholder(status)
	}
	view.updateFooter(status)
	App.ForceDraw()
}

func (view *erdGraphView) failed(err error) {
	view.loading = false
	message := "Could not load ERD: " + err.Error()
	if len(view.graph.Entities) == 0 {
		view.canvas.SetPlaceholder(message)
	}
	view.updateFooter(message)
	App.ForceDraw()
}

func (view *erdGraphView) loaded(schema erd.Schema, graph erd.Graph) {
	view.loading = false
	view.schema = schema
	view.graph = graph
	view.canvas.SetPlaceholder("")
	view.canvas.SetGraph(graph)
	view.updateFooter(fmt.Sprintf("%d entities · %d relations", len(graph.Entities), len(graph.Relationships)))
	App.ForceDraw()
}

func (view *erdGraphView) updateFooter(status string) {
	typesState, nullabilityState := "off", "off"
	if view.canvas.showDataTypes {
		typesState = "on"
	}
	if view.canvas.showNullability {
		nullabilityState = "on"
	}
	navigation := fmt.Sprintf("%s/%s entity · %s expand · %s/%s/%s/%s pan · %s columns",
		erdKeyForCommand(commands.ERDSelectPrevious), erdKeyForCommand(commands.ERDSelectNext),
		erdKeyForCommand(commands.ERDExpand), erdKeyForCommand(commands.ERDPanUp), erdKeyForCommand(commands.ERDPanDown),
		erdKeyForCommand(commands.ERDPanLeft), erdKeyForCommand(commands.ERDPanRight),
		erdKeyForCommand(commands.ERDToggleColumns))
	details := fmt.Sprintf("%s types:%s · %s null:%s · %s details · %s export · %s close · 1 exact/o optional/* many/? unknown",
		erdKeyForCommand(commands.ERDToggleDataTypes), typesState,
		erdKeyForCommand(commands.ERDToggleNullability), nullabilityState,
		erdKeyForCommand(commands.ERDDetails),
		erdKeyForCommand(commands.ERDExportMermaid), erdKeyForCommand(commands.ERDClose))
	view.footer.SetText(status + "\n" + navigation + "\n" + details)
}

func (view *erdGraphView) openDetails(ref erd.TableRef) {
	if view == nil || view.ctx.Err() != nil || mainPages.HasPage(pageNameERDDetail) {
		return
	}
	var table erd.Table
	for _, entity := range view.schema.Tables {
		if entity.Schema == ref.Schema && entity.Name == ref.Name {
			table = entity
			break
		}
	}
	schema := view.schema
	if table.Name == "" {
		for _, entity := range view.graph.Entities {
			if entity.Table.Schema == ref.Schema && entity.Table.Name == ref.Name {
				table = entity.Table
				break
			}
		}
	}
	if table.Name == "" {
		return
	}
	detail := newERDDetailView(schema, table, func() {
		mainPages.RemovePage(pageNameERDDetail)
		App.SetFocus(view.canvas)
	}, view.showHelp)
	mainPages.AddPage(pageNameERDDetail, detail, true, true)
	App.SetFocus(detail.text)
}

func (view *erdGraphView) showHelp() {
	if view == nil || view.home == nil {
		return
	}
	view.home.showHelp()
}

func (view *erdGraphView) displayOptionsChanged(showDataTypes, showNullability bool) {
	if err := app.App.SaveERDDisplayOptions(showDataTypes, showNullability); err != nil {
		view.updateFooter("Display updated, but could not save preferences: " + err.Error())
		return
	}
	view.updateFooter("Display preferences saved")
}

func erdKeyForCommand(command commands.Command) string {
	for _, bind := range app.Keymaps.Group(app.ERDGroup) {
		if bind.Cmd == command {
			return bind.Key.String()
		}
	}
	return ""
}

func (view *erdGraphView) cancelExport() bool {
	if view.exportCancel == nil {
		return false
	}
	view.exportCancel()
	view.exportCancel = nil
	view.updateFooter("Export canceled")
	App.ForceDraw()
	return true
}

func (view *erdGraphView) close() {
	if view.cancelExport() {
		return
	}
	if view.loadCancel != nil {
		view.loadCancel()
		view.loadCancel = nil
	}
	if view.cancel != nil {
		view.cancel()
	}
	mainPages.RemovePage(pageNameERDDetail)
	mainPages.RemovePage(pageNameERDExportConfirm)
	mainPages.RemovePage(pageNameERDExportForm)
	mainPages.RemovePage(pageNameERDView)
	if view.home != nil && view.home.Tree != nil {
		App.SetFocus(view.home.Tree)
	}
}

func (view *erdGraphView) expand(ref erd.TableRef) {
	if view.loading || view.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(view.ctx)
	view.loadCancel = cancel
	view.loading = true
	view.updateFooter("Loading relationships for " + displayERDTableName(view.database, ref.Schema, ref.Name) + "…")
	existing := view.schema
	nextDepth := view.graph.Depth + 1
	go func() {
		neighborhood, err := view.home.loadERDNeighborhood(ctx, view.database, ref)
		var merged erd.Schema
		if err == nil {
			merged, err = erd.MergeSchemas(existing, neighborhood)
		}
		var expanded erd.Graph
		if err == nil {
			expanded, err = erd.BuildGraph(merged, view.graph.Root, nextDepth)
		}
		App.QueueUpdateDraw(func() {
			if view.ctx.Err() != nil {
				return
			}
			view.loadCancel = nil
			view.loading = false
			cancel()
			if err != nil {
				view.loading = false
				view.updateFooter("Expansion failed: " + err.Error())
				return
			}
			view.schema = merged
			view.graph = expanded
			view.canvas.SetGraph(expanded)
			view.canvas.SelectEntity(ref)
			view.updateFooter(fmt.Sprintf("Depth %d · %d entities · %d relations", expanded.Depth, len(expanded.Entities), len(expanded.Relationships)))
			App.ForceDraw()
		})
	}()
}

func (home *Home) loadERDNeighborhood(ctx context.Context, database string, ref erd.TableRef) (erd.Schema, error) {
	if home == nil || home.DBDriver == nil {
		return erd.Schema{}, fmt.Errorf("database connection is unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	switch home.DBDriver.GetProvider() {
	case drivers.DriverMySQL:
		ref.Schema = database
	case drivers.DriverSqlite, drivers.DriverClickHouse:
		ref.Schema = ""
	}
	cache := home.metadataCacheForConnection()
	key := metadataKey{database: database, schema: ref.Schema, table: ref.Name, kind: MetadataERDNeighborhood}
	load := func() (any, error) {
		if loader, ok := home.DBDriver.(erd.NeighborhoodLoader); ok {
			return loader.GetERDNeighborhood(ctx, database, ref)
		}
		loader, ok := home.DBDriver.(erd.Loader)
		if !ok {
			return nil, fmt.Errorf("ERD metadata is not supported by this driver")
		}
		schema, err := loader.GetERDSchema(ctx, database)
		if err != nil {
			return nil, err
		}
		return erd.ConnectedSchema(schema, ref.Schema, ref.Name)
	}
	done := cache.requestWithContext(ctx, key, nil, load)
	if done != nil {
		select {
		case <-ctx.Done():
			return erd.Schema{}, ctx.Err()
		case <-done:
		}
	}
	state, value, err := cache.result(key)
	if err != nil {
		return erd.Schema{}, err
	}
	if state != MetadataReady {
		return erd.Schema{}, fmt.Errorf("ERD metadata load did not complete")
	}
	schema, ok := value.(erd.Schema)
	if !ok {
		return erd.Schema{}, fmt.Errorf("cached ERD metadata has an invalid type")
	}
	return schema, nil
}
