// 本文件按需读取导出列，通过末行时间和编号分页，不重复统计全部匹配记录。
package httpapi

import (
	"context"
	"fmt"
	"strings"
)

// exportProjection 从固定清单选择需要读取的列，仅当要导出扩展字段时才读取对应的 JSON 属性。
func exportProjection(fields []string, item *PositionCandidate) (string, []any) {
	cols := []string{"cp.id", "cp.created_at"}
	dest := []any{&item.ID, &item.CreatedAt}
	var extra []string
	for _, field := range fields {
		switch field {
		case "candidate_name":
			cols = append(cols, "cp.candidate_name")
			dest = append(dest, &item.CandidateName)
		case "phone":
			cols = append(cols, "cp.phone")
			dest = append(dest, &item.Phone)
		case "email":
			cols = append(cols, "cp.email")
			dest = append(dest, &item.Email)
		case "education_level":
			cols = append(cols, "cp.education_level")
			dest = append(dest, &item.EducationLevel)
		case "work_years":
			cols = append(cols, "cp.work_years")
			dest = append(dest, &item.WorkYears)
		case "work_status":
			cols = append(cols, "cp.work_status")
			dest = append(dest, &item.WorkStatus)
		case "expected_position":
			cols = append(cols, "cp.expected_position")
			dest = append(dest, &item.ExpectedPosition)
		case "expected_region":
			cols = append(cols, "cp.work_region")
			dest = append(dest, &item.WorkRegion)
			extra = append(extra, "'expected_region',cp.library_fields->>'expected_region'")
		case "expected_salary":
			cols = append(cols, "cp.expected_salary_min", "cp.expected_salary_max")
			dest = append(dest, &item.ExpectedSalaryMin, &item.ExpectedSalaryMax)
			extra = append(extra, "'expected_salary_text',cp.library_fields->>'expected_salary_text'")
		case "age":
			cols = append(cols, "cp.birth_ym")
			dest = append(dest, &item.BirthYM)
			extra = append(extra, "'age',cp.library_fields->>'age'")
		case "gender", "wechat", "current_region", "current_position":
			extra = append(extra, "'"+field+"',cp.library_fields->>'"+field+"'")
		}
	}
	if len(extra) > 0 {
		cols = append(cols, "jsonb_build_object("+strings.Join(extra, ",")+")")
		dest = append(dest, jsonScanner(&item.LibraryFields))
	}
	return strings.Join(cols, ","), dest
}

// walkExportCandidates 复用列表权限与筛选，最多读取一批加一条；相同时间按编号升序续读，不使用随页码增加的偏移量。
func (s *PostgresCandidateStore) walkExportCandidates(ctx context.Context, tenant string, page candidateExportPage, visit func(PositionCandidate) error) error {
	where, args := buildCandidateWhere(tenant, page.Query)
	if c := page.After; c.ID != "" {
		if !screeningUUIDPattern.MatchString(c.ID) {
			return errExportRestart
		}
		args = append(args, c.CreatedAt, c.ID)
		where += fmt.Sprintf(" AND cp.created_at <= $%[1]d AND (cp.created_at < $%[1]d OR cp.id > $%[2]d)", len(args)-1, len(args))
	}
	args = append(args, builtinCandidateID, candidateExportRows+1)
	where += fmt.Sprintf(" AND cp.id <> $%d ORDER BY cp.created_at DESC, cp.id ASC LIMIT $%d", len(args)-1, len(args))
	var item PositionCandidate
	cols, dest := exportProjection(page.Fields, &item)
	// 碰到超长文本提前结束时也让驱动停止读取后续数据。
	queryCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	rows, err := s.db.QueryContext(queryCtx, "SELECT "+cols+" FROM candidate_profiles cp WHERE "+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err = rows.Scan(dest...); err != nil {
			return err
		}
		if err = visit(item); err != nil {
			cancel()
			return err
		}
	}
	return rows.Err()
}

// walkExportCandidates 内存模式复用相同的可见性和排序，在写工作簿之前释放简历库锁。
func (s *MemoryCandidateStore) walkExportCandidates(ctx context.Context, tenant string, page candidateExportPage, visit func(PositionCandidate) error) error {
	s.mu.Lock()
	items := s.matchingCandidatesLocked(tenant, page.Query)
	s.mu.Unlock()
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if c := page.After; c.ID != "" && (item.CreatedAt.After(c.CreatedAt) || item.CreatedAt.Equal(c.CreatedAt) && item.ID <= c.ID) {
			continue
		}
		if err := visit(item); err != nil {
			return err
		}
	}
	return nil
}
