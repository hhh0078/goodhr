// 本文件处理简历库的 Excel 导出，只允许网页登录用户读取可见的真实候选人基础信息。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

var (
	candidateDateZone       = chinaLocation()
	errEmptyCandidateExport = errors.New("这段时间没有符合条件的简历，换个日期或筛选条件试试。")
)

type candidateExportStore interface {
	walkExportCandidates(context.Context, string, candidateExportPage, func(PositionCandidate) error) error
}

type candidateExportRequest struct {
	Batch   bool              `json:"batch"`
	Cursor  string            `json:"cursor"`
	Filters map[string]string `json:"filters"`
	Fields  []string          `json:"fields"`
}

// query 只接受列表公开的筛选字段，拒绝分页、无效日期、未知列和重复列。
func (in candidateExportRequest) query(scope CandidateLibraryScope) (PositionCandidateQuery, error) {
	params := url.Values{}
	for name, value := range in.Filters {
		switch name {
		case "q", "phone", "position_id", "source_type", "region", "education_level", "work_years", "work_status", "tag", "folder_id", "creator", "created_from", "created_to":
			params.Set(name, value)
		default:
			return PositionCandidateQuery{}, errors.New("筛选条件没认出来，请刷新后重试。")
		}
	}
	q := candidateListQuery(params, scope.UserEmail, scope.IsAdmin)
	if q.CreatedFrom == "" || q.CreatedTo == "" || !validCandidateDate(q.CreatedFrom) || !validCandidateDate(q.CreatedTo) || q.CreatedFrom < "0001-01-01" || q.CreatedFrom > q.CreatedTo {
		return q, errors.New("请选好入库起止日期，结束日期不能早于开始日期。")
	}
	if len(in.Fields) == 0 {
		return q, errors.New("请至少选一项要导出的信息。")
	}
	seen := make(map[string]bool)
	for _, key := range in.Fields {
		if _, ok := candidateExportColumns[key]; !ok || seen[key] {
			return q, errors.New("有重复或不支持的导出项，请重新选择。")
		}
		seen[key] = true
	}
	return q, nil
}

// exportCandidates 从当前登录会话确定团队及权限，完整生成工作簿后再返回，避免下载半份文件。
func (s *CandidateService) exportCandidates(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "请从简历库点击导出。")
		return
	}
	scope, ok := s.libraryScope(w, r)
	if !ok {
		return
	}
	if scope.IsExtension || scope.UserEmail == "" || scope.TenantID == "" {
		writeError(w, http.StatusForbidden, "请登录 GoodHR 后台后再导出。")
		return
	}
	var in candidateExportRequest
	if !decodePrivateJSON(w, r, &in) {
		return
	}
	page, err := in.page(scope)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	store, ok := s.store.(candidateExportStore)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "简历库暂时无法导出，请稍后重试。")
		return
	}
	if !s.exports.acquire(scope.UserEmail) {
		w.Header().Set("Retry-After", "3")
		writeError(w, http.StatusTooManyRequests, "正在处理其他导出，请稍后再试。本批进度会保留。")
		return
	}
	defer s.exports.release(scope.UserEmail)
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	file, err := candidateWorkbook(ctx, store, scope.TenantID, page)
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "这批简历查询时间较长，请重试或缩小筛选范围。")
		return
	case errors.Is(err, errEmptyCandidateExport) && in.Cursor != "":
		writeError(w, http.StatusUnprocessableEntity, "剩余简历已变动，当前没有更多匹配项。")
		return
	case errors.Is(err, errEmptyCandidateExport), errors.Is(err, errExportCell), errors.Is(err, errExportRestart):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "表格没生成成功，请稍后重试或缩小日期范围。")
		return
	case file.Next != "" && !in.Batch:
		// 旧页面不识别下一批，宁可提示刷新也不能让它下载一份看似完整的部分结果。
		writeError(w, http.StatusUnprocessableEntity, errExportLegacy.Error())
		return
	}
	meta, err := json.Marshal(file)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "批次信息生成失败，请重新导出。")
		return
	}
	w.Header().Set("Access-Control-Expose-Headers", candidateExportHeader)
	w.Header().Set(candidateExportHeader, string(meta))
	query := page.Query
	buf := file.content
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="GoodHR-`+query.CreatedFrom+"_"+query.CreatedTo+`.xlsx"`)
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	_, _ = buf.WriteTo(w)
}

// candidateWorkbook 按列写入一批简历，实际发现下一条后才给出续传位置。中途出错时不返回残缺文件。
func candidateWorkbook(ctx context.Context, store candidateExportStore, tenant string, page candidateExportPage) (*candidateExportFile, error) {
	fields := page.Fields
	book := excelize.NewFile()
	defer book.Close()
	const sheet = "简历库"
	if err := book.SetSheetName("Sheet1", sheet); err != nil {
		return nil, err
	}
	writer, err := book.NewStreamWriter(sheet)
	if err != nil {
		return nil, err
	}
	style, err := book.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"09744E"}, Pattern: 1},
		Alignment: &excelize.Alignment{Vertical: "center"},
	})
	if err != nil {
		return nil, err
	}
	row := make([]any, len(fields))
	for i, key := range fields {
		col := candidateExportColumns[key]
		if err = writer.SetColWidth(i+1, i+1, col.width); err != nil {
			return nil, err
		}
		row[i] = excelize.Cell{StyleID: style, Value: col.title}
	}
	if err = writer.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return nil, err
	}
	if err = writer.SetRow("A1", row, excelize.RowOpts{Height: 24}); err != nil {
		return nil, err
	}
	file := &candidateExportFile{}
	var last candidateExportCursor
	size := 0
	now := time.Now().In(candidateDateZone)
	err = store.walkExportCandidates(ctx, tenant, page, func(item PositionCandidate) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if item.ID == builtinCandidateID {
			return nil
		}
		if file.Count >= candidateExportRows {
			return errExportHasMore
		}
		for i, key := range fields {
			// 全部按文字写入，保留手机号前导零，避免将等号开头的内容解释为公式。
			value := candidateExportValue(item, key, now)
			size += len(value)
			if size > candidateExportBytes && file.Count > 0 {
				return errExportHasMore
			}
			if utf8.RuneCountInString(value) > excelize.TotalCellChars {
				return errExportCell
			}
			row[i] = value
		}
		if err := writer.SetRow("A"+strconv.Itoa(file.Count+2), row); err != nil {
			return err
		}
		file.Count++
		last = candidateExportCursor{ID: item.ID, CreatedAt: item.CreatedAt.UTC()}
		return nil
	})
	if errors.Is(err, errExportHasMore) {
		file.Next, err = page.nextCursor(tenant, last)
	}
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if file.Count == 0 {
		return nil, errEmptyCandidateExport
	}
	if err = writer.Flush(); err != nil {
		return nil, err
	}
	file.content, err = book.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return file, ctx.Err()
}
