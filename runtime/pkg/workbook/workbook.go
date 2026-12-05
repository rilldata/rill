// Package workbook renders a canvas dashboard, described by a CanvasWorkbookExportRequest, as an Excel workbook.
package workbook

import (
	"archive/zip"
	"context"
	"io"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/xuri/excelize/v2"
	"google.golang.org/protobuf/encoding/protojson"
)

// Unmarshal decodes a request from its protojson encoding, the body the browser sends.
// Protojson holds every value of the body as a Go struct of tens of bytes, so a body decodes to many times its size;
// Unmarshal counts the body's values, object keys and objects first (see checkJSON),
// and rejects a body with more than a request at the caps holds.
// It returns a ValidationError for a body it rejects or can't decode.
func Unmarshal(body []byte) (*runtimev1.CanvasWorkbookExportRequest, error) {
	if err := checkJSON(body); err != nil {
		return nil, err
	}
	req := &runtimev1.CanvasWorkbookExportRequest{}
	// Unknown fields are ignored like on the gRPC-gateway routes, so a UI shipped ahead of the runtime can still export.
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(body, req); err != nil {
		return nil, validationErrorf("failed to parse request: %s", err)
	}
	return req, nil
}

// Write validates req and writes it to w as an .xlsx file.
// It stops with ctx's error once ctx is done: it checks between the rows of the data sheets,
// between the blocks of the dashboard sheets and before every write to them, and while it writes the file out.
func Write(ctx context.Context, w io.Writer, req *runtimev1.CanvasWorkbookExportRequest) error {
	if err := validate(req); err != nil {
		return err
	}

	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	styles, err := newStyleSet(f)
	if err != nil {
		return err
	}
	wr := &writer{
		ctx:            ctx,
		f:              f,
		req:            req,
		styles:         styles,
		names:          newNamer(),
		dataSheets:     make(map[string]*runtimev1.WorkbookDataSheet, len(req.DataSheets)),
		dataSheetNames: make(map[string]string, len(req.DataSheets)),
		formats:        make(map[string]*dataSheetFormats, len(req.DataSheets)),
	}
	if err := wr.createSheets(); err != nil {
		return err
	}
	// Selecting the first sheet reads every sheet, so it's done while they're empty:
	// once a sheet is streamed, reading it would decode what the stream holds of it.
	f.SetActiveSheet(0)
	// Data sheets go first so the charts on the dashboard sheets reference cells that exist.
	for _, ds := range req.DataSheets {
		if err := wr.writeDataSheet(wr.dataSheetNames[ds.Id], ds); err != nil {
			return err
		}
	}
	if err := wr.planPreviewFormats(); err != nil {
		return err
	}
	for i, sheet := range req.DashboardSheets {
		if err := wr.writeDashboardSheet(wr.dashboardSheetNames[i], sheet); err != nil {
			return err
		}
	}
	if err := f.SetDocProps(&excelize.DocProperties{Title: req.Meta.GetTitle(), Creator: "Rill"}); err != nil {
		return err
	}
	// Excelize compresses the file into a buffer before copying it to w, so the context is checked under the compression.
	f.SetZipWriter(func(w io.Writer) excelize.ZipWriter { return zip.NewWriter(ctxWriter{ctx: ctx, w: w}) })
	return f.Write(w)
}

// writer holds the state of one call to Write.
type writer struct {
	// The context of the call to Write, which every write to a dashboard sheet checks (see reserve).
	ctx    context.Context
	f      *excelize.File
	req    *runtimev1.CanvasWorkbookExportRequest
	styles *styleSet
	names  *namer
	// Sheet names in the order of req.DashboardSheets.
	dashboardSheetNames []string
	// Data sheets and their sheet names by data sheet id.
	dataSheets     map[string]*runtimev1.WorkbookDataSheet
	dataSheetNames map[string]string
	// The conditional formats of each data sheet by data sheet id, resolved once (see sheetFormats).
	formats map[string]*dataSheetFormats
	// Whether each table preview gets its data sheet's formats, in workbook order (see planPreviewFormats),
	// and the number of previews written so far.
	previewPlans    []previewPlan
	previewsWritten int

	// What the dashboard sheets have used of the request's budgets (see validate.go):
	// the area of the sheets written before the current one, the cells written,
	// the merged ranges and sparklines added, and the rows of text laid out.
	area, cellWrites, merges, sparklines, textRows int
	// The dashboard sheet being written: the last column and row written to it and its area (see reserve),
	// the ranges to merge once its cells are written (see applyMerges),
	// and whether ranges past maxDashboardMerges were left unmerged.
	lastCol, lastRow, sheetArea int
	pendingMerges               []gridRange
	mergesLeftOut               bool
}

// gridRange is a range of cells of a dashboard sheet, from its first cell to its last (1-based).
type gridRange struct {
	col, row, toCol, toRow int
}

// createSheets allocates every sheet up front, dashboard sheets first, so the workbook keeps the canvas order.
func (w *writer) createSheets() error {
	for i, sheet := range w.req.DashboardSheets {
		title := sheet.Title
		if title == "" {
			title = "Dashboard"
		}
		name := w.names.sheetName(title)
		if i == 0 {
			// A new workbook starts with "Sheet1"; it becomes the main dashboard sheet.
			if err := w.f.SetSheetName("Sheet1", name); err != nil {
				return err
			}
		} else if _, err := w.f.NewSheet(name); err != nil {
			return err
		}
		w.dashboardSheetNames = append(w.dashboardSheetNames, name)
	}
	for _, ds := range w.req.DataSheets {
		title := "Data"
		if ds.Title != "" {
			title = "Data - " + ds.Title
		}
		name := w.names.sheetName(title)
		if _, err := w.f.NewSheet(name); err != nil {
			return err
		}
		w.dataSheets[ds.Id] = ds
		w.dataSheetNames[ds.Id] = name
	}
	return nil
}

// ctxWriter fails its writes once its context is done, which stops excelize while it compresses the workbook.
type ctxWriter struct {
	ctx context.Context
	w   io.Writer
}

func (c ctxWriter) Write(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.w.Write(p)
}
