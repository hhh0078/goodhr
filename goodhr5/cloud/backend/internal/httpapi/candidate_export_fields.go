// 本文件限定允许导出的简历基础字段及中文显示规则，空值保持空白。
package httpapi

import (
	"strconv"
	"strings"
	"time"
)

var candidateExportColumns = map[string]struct {
	title string
	width float64
}{
	"candidate_name": {"姓名", 18}, "phone": {"手机号", 22}, "email": {"邮箱", 36}, "wechat": {"微信号", 24},
	"gender": {"性别", 10}, "age": {"年龄", 10}, "education_level": {"学历", 15}, "work_years": {"工作年限", 16},
	"current_region": {"现居地", 24}, "current_position": {"当前职位", 26}, "work_status": {"求职状态", 22},
	"expected_position": {"期望职位", 28}, "expected_region": {"期望地区", 24}, "expected_salary": {"期望薪资", 20},
	"created_at": {"入库时间", 24},
}

// candidateExportValue 与简历库列表的年龄、地区、工作年限和薪资展示保持一致，不推断缺失的联系方式。
func candidateExportValue(item PositionCandidate, key string, now time.Time) string {
	switch key {
	case "candidate_name":
		return item.CandidateName
	case "phone":
		return item.Phone
	case "email":
		return item.Email
	case "gender":
		switch strings.ToLower(candidateString(item.LibraryFields, key)) {
		case "男", "男性", "male", "m", "man":
			return "男"
		case "女", "女性", "female", "f", "woman":
			return "女"
		}
	case "age":
		if birth, err := time.Parse("2006-01", item.BirthYM); err == nil {
			age := now.Year() - birth.Year()
			if now.Month() < birth.Month() {
				age--
			}
			if age >= 0 && age < 120 {
				return strconv.Itoa(age)
			}
			return ""
		}
		return candidateString(item.LibraryFields, key)
	case "education_level":
		return item.EducationLevel
	case "work_years":
		years := strings.TrimSpace(item.WorkYears)
		if n, err := strconv.ParseFloat(years, 64); err == nil && n >= 0 {
			return years + "年"
		}
		return years
	case "work_status":
		return item.WorkStatus
	case "expected_position":
		return item.ExpectedPosition
	case "expected_region":
		return firstNonEmpty(candidateString(item.LibraryFields, key), item.WorkRegion)
	case "wechat", "current_region", "current_position":
		return candidateString(item.LibraryFields, key)
	case "expected_salary":
		minimum, maximum := item.ExpectedSalaryMin, item.ExpectedSalaryMax
		if minimum != nil && maximum != nil {
			return strconv.FormatFloat(*minimum, 'f', -1, 64) + "–" + strconv.FormatFloat(*maximum, 'f', -1, 64) + "K"
		}
		if minimum != nil {
			return strconv.FormatFloat(*minimum, 'f', -1, 64) + "K 起"
		}
		if maximum != nil {
			return strconv.FormatFloat(*maximum, 'f', -1, 64) + "K 内"
		}
		return candidateString(item.LibraryFields, "expected_salary_text")
	case "created_at":
		if !item.CreatedAt.IsZero() {
			return item.CreatedAt.In(candidateDateZone).Format(time.DateTime)
		}
	}
	return ""
}
