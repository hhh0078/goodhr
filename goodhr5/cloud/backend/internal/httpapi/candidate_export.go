// 本文件处理简历库的 Excel 导出，只允许网页登录用户读取可见的真实候选人基础信息。
package httpapi

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/xuri/excelize/v2"
)

var (
	candidateDateZone       = chinaLocation()
	errEmptyCandidateExport = errors.New("这段时间没有符合条件的简历，换个日期或筛选条件试试。")
	errLargeCandidateExport = errors.New("结果超过 Excel 单表容量，请缩小日期范围后分批导出。")
)

type candidateExportStore interface {
	walkExportCandidates(context.Context, string, PositionCandidateQuery, func(PositionCandidate) error) error
}

type candidateExportRequest struct {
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
	query, err := in.query(scope)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	store, ok := s.store.(candidateExportStore)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "简历库暂时无法导出，请稍后重试。")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	buf, err := candidateWorkbook(ctx, store, scope.TenantID, query, in.Fields)
	switch {
	case errors.Is(err, errEmptyCandidateExport), errors.Is(err, errLargeCandidateExport):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "表格没生成成功，请稍后重试或缩小日期范围。")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="GoodHR-`+query.CreatedFrom+"_"+query.CreatedTo+`.xlsx"`)
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	_, _ = buf.WriteTo(w)
}

// candidateWorkbook 流式写入单张工作表，冻结表头，按请求顺序生成列，遇到中断或容量不足时放弃整份结果。
func candidateWorkbook(ctx context.Context, store candidateExportStore, tenant string, query PositionCandidateQuery, fields []string) (*bytes.Buffer, error) {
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
	n := 1
	now := time.Now().In(candidateDateZone)
	err = store.walkExportCandidates(ctx, tenant, query, func(item PositionCandidate) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if item.ID == builtinCandidateID {
			return nil
		}
		if n >= excelize.TotalRows {
			return errLargeCandidateExport
		}
		n++
		for i, key := range fields {
			// 所有用户内容都用字符串写入，保留手机号前导零和加号，等号开头也不会成为公式。
			row[i] = candidateExportValue(item, key, now)
		}
		return writer.SetRow("A"+strconv.Itoa(n), row)
	})
	if err != nil {
		return nil, err
	}
	if n == 1 {
		return nil, errEmptyCandidateExport
	}
	if err = writer.Flush(); err != nil {
		return nil, err
	}
	return book.WriteToBuffer()
}

// walkExportCandidates 复用列表的团队、成员和收藏夹条件，用一次查询按入库时间读真实候选人，不加载简历全文、头像和跟进历史。
func (s *PostgresCandidateStore) walkExportCandidates(ctx context.Context, tenant string, query PositionCandidateQuery, visit func(PositionCandidate) error) error {
	where, args := buildCandidateWhere(tenant, query)
	rows, err := s.db.QueryContext(ctx, `
	SELECT cp.id, cp.candidate_name, cp.phone, cp.email, cp.birth_ym, cp.education_level, cp.work_years,
	       cp.work_region, cp.expected_position, cp.expected_salary_min, cp.expected_salary_max, cp.work_status, cp.created_at,
	       jsonb_build_object('gender',cp.library_fields->>'gender','age',cp.library_fields->>'age',
	           'wechat',cp.library_fields->>'wechat','current_region',cp.library_fields->>'current_region',
	           'current_position',cp.library_fields->>'current_position','expected_region',cp.library_fields->>'expected_region',
	           'expected_salary_text',cp.library_fields->>'expected_salary_text')
	FROM candidate_profiles cp WHERE `+where+` ORDER BY cp.created_at DESC, cp.id ASC`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item PositionCandidate
		if err = rows.Scan(&item.ID, &item.CandidateName, &item.Phone, &item.Email, &item.BirthYM, &item.EducationLevel, &item.WorkYears,
			&item.WorkRegion, &item.ExpectedPosition, &item.ExpectedSalaryMin, &item.ExpectedSalaryMax, &item.WorkStatus,
			&item.CreatedAt, jsonScanner(&item.LibraryFields)); err != nil {
			return err
		}
		if err = visit(item); err != nil {
			return err
		}
	}
	return rows.Err()
}

// walkExportCandidates 内存存储复用列表匹配逻辑，跳过分页并支持取消。
func (s *MemoryCandidateStore) walkExportCandidates(ctx context.Context, tenant string, query PositionCandidateQuery, visit func(PositionCandidate) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.matchingCandidatesLocked(tenant, query) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := visit(item); err != nil {
			return err
		}
	}
	return nil
}
