// 本文件在岗位 JD 识别后核对问答范围和待确认点，不修改已有岗位或通用筛选规则。
package httpapi

import (
	"regexp"
	"strings"
)

var (
	jdHolidayShift    = regexp.MustCompile("节假日|法定假日|节日|国庆|春节")
	jdRegularOvertime = regexp.MustCompile("平时|平常|日常|工作日|加班|延时|延长工时|正常班")
	jdOtherLocation   = regexp.MustCompile("^(公司)?(总部|注册地址|面试|初试|复试|应聘|投递|薪资|任职要求|岗位要求)")
	jdOtherStart      = regexp.MustCompile("^(任职|应聘|岗位要求|工作内容|工作地点|薪资|面试|(需(要)?|须)[具能会持熟]|学历|熟练|有.+经验)")
	jdArrival         = regexp.MustCompile("到岗|入职|报到|上岗")
	jdDeadline        = regexp.MustCompile("天内|日内|周内|月内|年内|之内|时间|尽快|随时|最早|月底|月初|可.{0,8}(入职|到岗|报到)|[日号天周月]前")
	jdStrict          = regexp.MustCompile("必须|必需|务必|硬性|最迟|不得晚于|限定|须|需(要)?在|需(要)?(到岗|入职)|要求.{0,10}(内|前|到岗|入职)")
	jdAttachment      = regexp.MustCompile("(简历|投递|应聘|申请材料).{0,12}(请附|需附|须附|附上|附带|随附|请提供|请提交|请一并提交).+")
	jdNoAttachment    = regexp.MustCompile("无需|不用|不必|不需|不要求|请勿|不要|禁止|严禁|不得|勿附")
	jdCompanyAddress  = regexp.MustCompile("公司(地址|位于|在|坐落|办公地)|总部|注册地址|企业地址|办公地址")
	jdAnswerLimits    = regexp.MustCompile("试用期|转正|除外|除了|仅限|只限|上限|至少|不低于|不超过|另计|自理|不包|不提供|但|例外|另行|按实际|[0-9０-９%％]|每[月日天周年单次个]|小时|税[前后]|底薪|封顶")
)

// refineJDAnswers 将段落中不属于当前问题的内容排除，保留原文的时间、否定和前提。
func refineJDAnswers(jd string, company, answers map[string]string) {
	for key, other := range map[string]*regexp.Regexp{"location": jdOtherLocation, "start": jdOtherStart} {
		value := answers[key]
		for i, r := range value {
			if r != '。' && r != '！' && r != '；' && r != ';' {
				continue
			}
			if other.MatchString(strings.TrimSpace(value[i+len(string(r)):])) {
				answers[key] = strings.TrimSpace(value[:i])
				break
			}
		}
	}
	if text := answers["overtime"]; jdHolidayShift.MatchString(text) && !jdRegularOvertime.MatchString(text) {
		delete(answers, "overtime")
	}
	if addr := company["address"]; addr != "" && strings.Contains(answers["location"], addr) &&
		!jdCompanyAddress.MatchString(jd) {
		delete(company, "address")
	}
	// 仅在整组均是已知福利名词时，才把共享否定词分配给各栏，防止截取后半句变成肯定。
	for _, sentence := range strings.FieldsFunc(jd, func(r rune) bool { return strings.ContainsRune("。！？；;\n", r) }) {
		sentence = strings.TrimSpace(sentence)
		if !strings.HasPrefix(sentence, "不提供") || !strings.ContainsAny(sentence, "、和及") {
			continue
		}
		for key, value := range jdSeparateBenefits(sentence) {
			old := strings.TrimSuffix(answers[key], "。")
			if old != "" && strings.Contains(sentence, old) {
				answers[key] = value
			}
		}
	}
}

// jdSeparateBenefits 只拆分共用否定词且每项均可归类的并列名词，复杂句保留原文以免丢失例外。
func jdSeparateBenefits(text string) map[string]string {
	const prefix = "不提供"
	parts := map[string]string{}
	for _, name := range strings.FieldsFunc(strings.TrimPrefix(text, prefix), func(r rune) bool { return r == '、' || r == '和' || r == '及' }) {
		var key string
		switch name {
		case "社保", "公积金", "五险", "五险一金", "住房公积金":
			key = "benefits"
		case "交通补贴", "通勤补贴", "交通补助", "班车":
			key = "commute"
		case "食宿", "住宿", "工作餐", "午餐", "餐补":
			key = "meals"
		default:
			return nil
		}
		if parts[key] == "" {
			parts[key] = prefix + name
		} else {
			parts[key] += "、" + name
		}
	}
	return parts
}

// jdArrivalIsFlexible 用原文分句复核模型可能截去的“须在”等限制，不从到岗时间推断硬性门槛。
func jdArrivalIsFlexible(jd string, c autoReplyConditionSuggestion) bool {
	clause := c.Source
	for _, part := range strings.FieldsFunc(jd, func(r rune) bool { return strings.ContainsRune("，,。；;！!?？\n", r) }) {
		if strings.Contains(part, c.Content) && jdArrival.MatchString(part) {
			clause = part
			break
		}
	}
	if !jdArrival.MatchString(clause) || !jdDeadline.MatchString(clause) {
		return false
	}
	// “无需在两周内入职”不能被“需在”或“须”误判为硬性要求。
	return !jdStrict.MatchString(clause) || strings.Contains(clause, "无需") || strings.Contains(clause, "无须")
}

// jdMaterialRequests 补上简历明确要求附带的材料，仍须经过原文、敏感项及数量校验。
func jdMaterialRequests(jd string) []autoReplyConditionSuggestion {
	var items []autoReplyConditionSuggestion
	for _, part := range strings.FieldsFunc(jd, func(r rune) bool { return strings.ContainsRune("，,。；;！!?？\n", r) }) {
		part = strings.TrimSpace(part)
		if jdAttachment.MatchString(part) && !jdNoAttachment.MatchString(part) {
			items = append(items, autoReplyConditionSuggestion{Content: part, Source: part, Type: "confirm"})
		}
	}
	return items
}

// jdDuplicateMaterial 避免模型已提取附件要求时再加入同一句较长的原文。
func jdDuplicateMaterial(existing []autoReplyConditionSuggestion, c autoReplyConditionSuggestion) bool {
	if !jdAttachment.MatchString(c.Content) {
		return false
	}
	for _, prev := range existing {
		if strings.HasSuffix(c.Content, prev.Content) || strings.HasSuffix(prev.Content, c.Content) {
			return true
		}
	}
	return false
}
