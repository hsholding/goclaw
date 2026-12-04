package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/bus"
)

// The export reads a whole customer list in one tool call. Doing it from the
// model meant one call per customer to find the latest note, which hit the
// loop guard after forty or so and left anh Pháp without his file three times
// on 30/11. Here the paging and the note reads happen in code.
const (
	crmExportPageSize    = 50
	crmExportMaxRows     = 2000
	crmExportNoteWorkers = 4
	crmExportMaxSaleTabs = 20
	crmExportTimeout     = 4 * time.Minute
)

type crmExportRow struct {
	c    antcrm.CRMCustomer
	note *antcrm.TimelineEntry
}

// export writes every customer the asker may see — optionally one
// salesperson's — to an Excel file with the latest note of each, a summary
// sheet first and one sheet per salesperson, and sends it in the chat.
func (t *CRMTool) export(ctx context.Context, person string, args map[string]any) *Result {
	if ToolPeerKindFromCtx(ctx) == "group" {
		return ErrorResult("export is only done in a private chat: the file carries customers' phone numbers. " +
			"Tell them to message you privately and ask again there.")
	}
	workspace := ToolWorkspaceFromCtx(ctx)
	if workspace == "" {
		return ErrorResult("no workspace to save the file in")
	}
	ctx, cancel := context.WithTimeout(ctx, crmExportTimeout)
	defer cancel()

	q := antcrm.CustomerQuery{Limit: crmExportPageSize}
	who := asString(args["assignee"])
	if who != "" {
		id, err := t.resolveStaff(ctx, who)
		if err != nil {
			return ErrorResult(err.Error())
		}
		q.AssigneeID = id
	}

	var customers []antcrm.CRMCustomer
	for {
		page, err := t.deps.Client.ListCustomers(ctx, person, q)
		if err != nil {
			return ErrorResult(crmErrorText(err))
		}
		customers = append(customers, page.Items...)
		if !page.Pagination.HasMore || len(page.Items) == 0 || len(customers) >= crmExportMaxRows {
			break
		}
		q.Offset += len(page.Items)
	}
	if len(customers) == 0 {
		return NewResult("No customers to export: the CRM shows none to this person" +
			map[bool]string{true: " for that salesperson.", false: "."}[who != ""])
	}

	rows := make([]crmExportRow, len(customers))
	withNotes := true
	if v, ok := args["notes"].(bool); ok {
		withNotes = v
	}
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		noteFails int
	)
	next := make(chan int)
	for range crmExportNoteWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				rows[i].c = customers[i]
				if !withNotes {
					continue
				}
				entries, err := t.deps.Client.Timeline(ctx, person, customers[i].ID, 20)
				if err != nil {
					mu.Lock()
					noteFails++
					mu.Unlock()
					continue
				}
				for j := range entries {
					if entries[j].DetailText() != "" {
						rows[i].note = &entries[j]
						break
					}
				}
			}
		}()
	}
	for i := range customers {
		next <- i
	}
	close(next)
	wg.Wait()

	sheets := buildCRMExportSheets(rows, time.Now().In(antcrm.Zone))
	dir := filepath.Join(workspace, exportExcelDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return ErrorResult(fmt.Sprintf("failed to create %s: %v", exportExcelDir, err))
	}
	name := "Khach CRM theo sale " + time.Now().In(antcrm.Zone).Format("02-01-2006")
	if who != "" {
		name = "Khach CRM " + who + " " + time.Now().In(antcrm.Zone).Format("02-01-2006")
	}
	path, err := reserveExportPath(dir, sanitizeExportFilename(name))
	if err != nil {
		return ErrorResult(err.Error())
	}
	if _, err := writeExcelWorkbook(path, sheets); err != nil {
		_ = os.Remove(path)
		return ErrorResult(fmt.Sprintf("failed to build the Excel file: %v", err))
	}
	caption := fmt.Sprintf("Danh sách %d khách trên Ant CRM (theo quyền xem của anh/chị), kèm ghi chú mới nhất.", len(customers))
	media := bus.MediaFile{Path: path, Filename: filepath.Base(path), MimeType: exportExcelMime, Caption: caption}
	if dm := DeliveredMediaFromCtx(ctx); dm != nil {
		dm.Mark(path)
	}
	rel := filepath.ToSlash(filepath.Join(exportExcelDir, filepath.Base(path)))
	msg := fmt.Sprintf("Excel file created: %s — %d customers, %d salesperson sheet(s) plus a summary. "+
		"It is delivered to them automatically — do NOT send it again. Tell them in one or two lines what is in it. "+
		"These are the customers THIS person may see on the CRM, not every customer in the company.",
		rel, len(customers), len(sheets)-1)
	if noteFails > 0 {
		msg += fmt.Sprintf(" The latest note could not be read for %d customer(s); say so.", noteFails)
	}
	if len(customers) >= crmExportMaxRows {
		msg += fmt.Sprintf(" The list was cut at %d customers; say so.", crmExportMaxRows)
	}
	result := SilentResult(msg)
	result.Media = []bus.MediaFile{media}
	result.Deliverable = rel
	return result
}

// buildCRMExportSheets lays the rows out as a summary sheet and one sheet per
// salesperson, largest book first.
func buildCRMExportSheets(rows []crmExportRow, now time.Time) []exportSheet {
	by := map[string][]crmExportRow{}
	for _, r := range rows {
		owner := "(chưa giao)"
		if r.c.Assignee != nil && strings.TrimSpace(r.c.Assignee.FullName) != "" {
			owner = strings.TrimSpace(r.c.Assignee.FullName)
		}
		by[owner] = append(by[owner], r)
	}
	owners := make([]string, 0, len(by))
	for o := range by {
		owners = append(owners, o)
	}
	sort.Slice(owners, func(i, j int) bool {
		if len(by[owners[i]]) != len(by[owners[j]]) {
			return len(by[owners[i]]) > len(by[owners[j]])
		}
		return owners[i] < owners[j]
	})
	// Past the tab limit the smallest books share one sheet.
	if len(owners) > crmExportMaxSaleTabs {
		rest := "Khác"
		for _, o := range owners[crmExportMaxSaleTabs-1:] {
			by[rest] = append(by[rest], by[o]...)
		}
		owners = append(owners[:crmExportMaxSaleTabs-1], rest)
	}

	stageSet := map[string]bool{}
	for _, r := range rows {
		stageSet[stageName(r.c)] = true
	}
	stages := make([]string, 0, len(stageSet))
	for s := range stageSet {
		stages = append(stages, s)
	}
	sort.Strings(stages)

	summary := exportSheet{name: "Tổng hợp", headers: append(append([]string{"Sale phụ trách", "Tổng khách"}, stages...), "Có ghi chú")}
	total := make([]any, 0, len(stages)+3)
	total = append(total, "TỔNG "+now.Format("02/01/2006 15:04"), len(rows))
	for _, s := range stages {
		n := 0
		for _, r := range rows {
			if stageName(r.c) == s {
				n++
			}
		}
		total = append(total, n)
	}
	noted := 0
	for _, r := range rows {
		if r.note != nil {
			noted++
		}
	}
	total = append(total, noted)

	sheets := []exportSheet{summary}
	used := map[string]bool{"tổng hợp": true}
	headers := []string{"Mã KH", "Tên khách", "SĐT", "Giai đoạn", "Dự án", "Nguồn", "Vào CRM", "Lịch hẹn tới",
		"Ghi chú mới nhất", "Ngày ghi chú", "Người ghi", "Link"}
	for i, o := range owners {
		list := by[o]
		sort.Slice(list, func(a, b int) bool { return custNo(list[a].c) > custNo(list[b].c) })
		line := []any{o, len(list)}
		for _, s := range stages {
			n := 0
			for _, r := range list {
				if stageName(r.c) == s {
					n++
				}
			}
			line = append(line, n)
		}
		n := 0
		for _, r := range list {
			if r.note != nil {
				n++
			}
		}
		sheets[0].rows = append(sheets[0].rows, append(line, n))

		sh := exportSheet{name: uniqueSheetName(sanitizeSheetName(o), i+2, used), headers: headers}
		for _, r := range list {
			c := r.c
			row := []any{nilIfZero(custNo(c)), c.FullName, c.Phone, stageName(c), catName(c.DuAn), strOrEmpty(c.Source),
				timeOrEmpty(c.CRMEnteredAt, "02/01/2006"), timeOrEmpty(c.NextAppointment, "02/01/2006 15:04")}
			if r.note != nil {
				writer := ""
				if r.note.Actor != nil {
					writer = r.note.Actor.Name
				}
				row = append(row, r.note.DetailText(), r.note.OccurredAt.In(antcrm.Zone).Format("02/01/2006 15:04"), writer)
			} else {
				row = append(row, "", "", "")
			}
			row = append(row, antcrm.CustomerLink(c.ProfileURL, c.ID))
			sh.rows = append(sh.rows, row)
		}
		sheets = append(sheets, sh)
	}
	sheets[0].rows = append(sheets[0].rows, total)
	return sheets
}

func stageName(c antcrm.CRMCustomer) string {
	if c.CRMStatus != nil && c.CRMStatus.Name != "" {
		return c.CRMStatus.Name
	}
	return "(không rõ)"
}

func catName(c *antcrm.Category) string {
	if c == nil {
		return ""
	}
	return c.Name
}

func custNo(c antcrm.CRMCustomer) int {
	if c.CustomerNo == nil {
		return 0
	}
	return *c.CustomerNo
}

func nilIfZero(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func timeOrEmpty(t *time.Time, layout string) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.In(antcrm.Zone).Format(layout)
}
