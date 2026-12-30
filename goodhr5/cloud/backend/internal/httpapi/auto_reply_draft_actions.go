// 本文件将 AI 建议转换成可撤销的网页草稿；只允许自动回复资料操作，整次校验失败不返回任何部分修改。
package httpapi

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var errDraftAction = newAutoReplyValidationError("这次没看准要改的内容，草稿没动。请说清岗位、项目和新内容。")

// apply 解析单个严格 JSON，任何一个目标含糊或字段不合法都放弃整次结果。
func (d *replyDraftSession) apply(raw string) (replyDraftPlan, error) {
	var p replyDraftPlan
	if strictAssistantJSON([]byte(cleanAITextOutput(raw)), &p) != nil || p.Actions == nil || len(p.Actions) > 160 || utf8.RuneCountInString(p.Message) > 1600 {
		return p, errDraftAction
	}
	switch p.Open {
	case "", "faq", "phrases", "settings", "company", "inbox", "mail", "shared", "trial", "logs":
	default:
		return p, errDraftAction
	}
	if len(p.Actions) == 0 && p.Open == "" && strings.TrimSpace(p.Message) == "" {
		return p, errDraftAction
	}
	// “所选岗位”始终指发出本轮指令时的勾选，不能被同一句里的退出、换公司等操作改变。
	d.Selected = make(map[string]bool)
	for _, j := range d.Jobs {
		d.Selected[j.ID] = j.Platform == d.Input.Platform && j.Company == d.Input.Company && j.Enabled
	}
	initial := len(d.Input.Companies)
	for _, op := range p.Actions {
		if strings.HasPrefix(op.Op, "company") {
			if err := d.companyAction(op, initial); err != nil {
				return p, err
			}
			continue
		}
		targets, err := d.resolveJobs(op.Target)
		if err != nil {
			return p, err
		}
		for _, j := range targets {
			label, err := d.editJob(j, op, initial)
			if err != nil {
				return p, err
			}
			if !slices.Contains(d.Touched, j.ID) {
				d.Touched = append(d.Touched, j.ID)
			}
			d.Changes = append(d.Changes, j.Name+" · "+label)
		}
	}
	for _, j := range d.Jobs {
		if !slices.Contains(d.Touched, j.ID) {
			continue
		}
		if err := validateReplyAnswers(j.FAQ); err != nil {
			return p, err
		}
		if err := validateCustomFAQSize(j.Settings.Description, j.FAQ, j.Name); err != nil {
			return p, err
		}
		// 执行完同一轮的全部指令再移除，避免后面的条件序号发生变化。
		j.Settings.Conditions = slices.DeleteFunc(j.Settings.Conditions, func(c PositionReplyCondition) bool { return c.Type == deletedDraftCondition })
		item := j.Settings.config(j.ID, "draft", j.Company, j.Enabled)
		if err := validatePositionAutoReplyConfig(item); err != nil {
			return p, err
		}
		if err := validateReplyPhrases(item.PhraseOverrides, false, effectiveResume(item, d.Library)); err != nil {
			return p, err
		}
	}
	if len(d.Changes) > 0 {
		p.Message = "已改到左侧草稿，保存后生效。"
	}
	return p, nil
}

// effectiveResume 兼容旧岗位中较长的索简历话术。
func effectiveResume(item PositionAutoReplyConfig, lib autoReplyLibrary) string {
	applyReplyLibrary(&item, lib)
	return item.ResumeRequestMessage
}

// resolveJobs 只解析本次已核验岗位，按名称定位时必须唯一；跨平台或同名需先明确范围。
func (d *replyDraftSession) resolveJobs(target string) ([]*replyWorkspaceJob, error) {
	var out []*replyWorkspaceJob
	if target == "current" && d.Input.Focus == "" {
		target = "selected"
	}
	for i := range d.Jobs {
		j := &d.Jobs[i]
		match := false
		switch target {
		case "current":
			match = j.ID == d.Input.Focus
		case "selected":
			match = d.Selected[j.ID]
		case "all":
			match = true
		default:
			match = target == fmt.Sprintf("J%d", i+1) || target == j.Name
		}
		if match {
			out = append(out, j)
		}
	}
	if len(out) == 0 {
		return nil, newAutoReplyValidationError("请先选岗位，或直接告诉我完整的岗位名称。")
	}
	if target != "selected" && target != "all" && target != "current" {
		if len(out) != 1 {
			return nil, errDraftAction
		}
		for _, j := range d.Jobs {
			if j.Name != out[0].Name || j.ID == out[0].ID {
				continue
			}
			if out[0].ID != d.Input.Focus || !strings.Contains(d.Input.Text, "当前岗位") {
				return nil, newAutoReplyValidationErrorf("有多个「%s」，请在左边点选岗位名称后说“当前岗位”。", j.Name)
			}
		}
	}
	return out, nil
}

// companyIndex 使用公司短编号或唯一公司名，不允许引用本次已删除的档案。
func (d *replyDraftSession) companyIndex(key string, initial int) (int, error) {
	idx := -1
	for i, c := range d.Input.Companies {
		if c.Deleted {
			continue
		}
		if key == fmt.Sprintf("C%d", i+1) || key == c.Name || key == "company" && c.ID == d.Input.Company || key == "new" && i >= initial {
			if idx != -1 {
				return -1, errDraftAction
			}
			idx = i
		}
	}
	if idx < 0 {
		return -1, newAutoReplyValidationError("请告诉我要修改哪家公司的资料。")
	}
	return idx, nil
}

// companyAction 新建、修改或标记移除团队档案；真正保存时仍受数据库引用和更新时间保护。
func (d *replyDraftSession) companyAction(op replyDraftAction, initial int) error {
	value := ""
	if op.Value != nil {
		value = strings.TrimSpace(*op.Value)
	} else if op.Op != "company_remove" {
		return errDraftAction
	}
	if op.Op == "company_add" {
		if value == "" {
			return errDraftAction
		}
		d.Input.Companies = append(d.Input.Companies, replyDraftCompany{ID: "new_" + newAutoReplyErrorID(), Name: value})
		d.Changes = append(d.Changes, "新增公司 · "+value)
	} else {
		index, err := d.companyIndex(op.Target, initial)
		if err != nil {
			return err
		}
		c := &d.Input.Companies[index]
		switch op.Op {
		case "company_remove":
			if !d.Admin {
				return newAutoReplyValidationError("只有团队管理员可以删除公司档案。")
			}
			for _, j := range d.Jobs {
				if j.Company == c.ID {
					return newAutoReplyValidationErrorf("「%s」还在使用这家公司，请先核对岗位归属。", j.Name)
				}
			}
			c.Deleted = true
			d.Changes = append(d.Changes, "删除公司 · "+c.Name)
		case "company":
			fields := map[string]*string{"name": &c.Name, "address": &c.Address, "contact": &c.Contact, "overview": &c.Overview, "extra_info": &c.Extra}
			labels := map[string]string{"name": "公司名称", "address": "地址", "contact": "联系方式", "overview": "公司简介", "extra_info": "补充信息"}
			if fields[op.Key] == nil {
				return errDraftAction
			}
			d.Changes = append(d.Changes, c.Name+" · "+labels[op.Key]+" → "+firstNonEmpty(value, "清空"))
			*fields[op.Key] = value
		default:
			return errDraftAction
		}
	}
	names := map[string]bool{}
	for _, c := range d.Input.Companies {
		if c.Deleted {
			continue
		}
		if err := validateCompanyProfile(c.profile()); err != nil {
			return err
		}
		if names[c.Name] {
			return newAutoReplyValidationError("已有同名公司，请核对公司名称。")
		}
		names[c.Name] = true
	}
	return nil
}

// editJob 只更新对外资料、启用范围与岗位配置，不改变招聘任务和账号状态。
func (d *replyDraftSession) editJob(j *replyWorkspaceJob, op replyDraftAction, initial int) (string, error) {
	v := ""
	if op.Value != nil {
		v = strings.TrimSpace(*op.Value)
	}
	if op.Op == "bind" {
		idx, err := d.companyIndex(v, initial)
		if err != nil {
			return "", err
		}
		target := d.Input.Companies[idx]
		if j.Company != "" && j.Company != target.ID {
			j.FAQ = map[string]string{}
		}
		j.Company = target.ID
		return "所属公司 → " + target.Name, nil
	}
	if j.Company == "" && (op.Op == "faq" || op.Op == "participate" && v == "on" || op.Op == "copy_blank") {
		idx, err := d.companyIndex("company", initial)
		if err != nil {
			return "", err
		}
		j.Company = d.Input.Companies[idx].ID
	}
	switch op.Op {
	case "copy_blank":
		src, err := d.resolveJobs(v)
		if err != nil || len(src) != 1 || src[0].Company != j.Company {
			return "", newAutoReplyValidationError("只能从同一公司的一个岗位复制问答。")
		}
		for k, answer := range src[0].FAQ {
			if strings.HasPrefix(k, customFAQPrefix) {
				for old := range j.FAQ {
					if strings.HasPrefix(old, customFAQPrefix) && replyQuestionIdentity(k) == replyQuestionIdentity(old) {
						k = old
						break
					}
				}
			}
			if answer != "" && j.FAQ[k] == "" {
				j.FAQ[k] = answer
			}
		}
		return "从" + src[0].Name + "填补空白答案", nil
	case "faq", "faq_remove", "faq_rename":
		return editDraftFAQ(j.FAQ, op, v)
	case "phrase", "phrase_add", "phrase_reset", "phrase_remove":
		return d.editPhrase(j.Settings, op, v)
	case "ai_note":
		if op.Value == nil {
			return "", errDraftAction
		}
		j.Settings.AINote = &v
		if v == "" {
			return "清空 AI 备注", nil
		}
		return "更新 AI 备注", nil
	case "description":
		if op.Value == nil {
			return "", errDraftAction
		}
		j.Settings.Description = v
		j.Description = v
		return "岗位说明 → " + firstNonEmpty(v, "清空"), nil
	case "interval", "limit":
		n, err := strconv.Atoi(v)
		if err != nil {
			return "", errDraftAction
		}
		if op.Op == "interval" {
			j.Settings.Interval = n
			return "检查间隔 → " + v + " 秒", nil
		}
		j.Settings.Limit = n
		return "每次处理 → " + v + " 个会话", nil
	case "participate":
		if v != "on" && v != "off" {
			return "", errDraftAction
		}
		j.Enabled = v == "on"
		if j.Enabled {
			return "加入自动回复", nil
		}
		return "退出自动回复", nil
	case "condition", "condition_add", "condition_remove", "condition_switch":
		return editDraftCondition(j.Settings, op, v)
	}
	return "", errDraftAction
}

// editDraftFAQ 保留预设题目，允许清空答案；自定义题可以新增、改名及整题删除。
func editDraftFAQ(answers map[string]string, op replyDraftAction, v string) (string, error) {
	key := strings.TrimSpace(op.Key)
	title := strings.TrimPrefix(key, customFAQPrefix)
	if title == "" {
		return "", errDraftAction
	}
	custom := true
	for _, f := range replyFAQKeys {
		if f[0] == key || replyQuestionIdentity(f[2]) == replyQuestionIdentity(title) {
			key, title, custom = f[0], f[2], false
			break
		}
	}
	if custom {
		if !strings.HasPrefix(key, customFAQPrefix) {
			return "", errDraftAction
		}
		for k := range answers {
			if strings.HasPrefix(k, customFAQPrefix) && replyQuestionIdentity(strings.TrimPrefix(k, customFAQPrefix)) == replyQuestionIdentity(title) {
				key = k
			}
		}
	}
	answer, ok := answers[key]
	switch op.Op {
	case "faq_remove":
		if !ok {
			return "", newAutoReplyValidationErrorf("没找到已填的「%s」，请确认题目。", title)
		}
		delete(answers, key)
		if custom {
			return "删除问题 · " + title, nil
		}
		return "清空答案 · " + title, nil
	case "faq_rename":
		if !custom || !ok || v == "" {
			return "", errDraftAction
		}
		if _, dup := answers[customFAQPrefix+v]; dup {
			return "", errDraftAction
		}
		delete(answers, key)
		answers[customFAQPrefix+v] = answer
		return title + " → " + v, nil
	case "faq":
		if op.Value == nil {
			return "", errDraftAction
		}
		answers[key] = v
		return title + " → " + firstNonEmpty(v, "留空"), nil
	}
	return "", errDraftAction
}

const deletedDraftCondition = "__removed__"

// editDraftCondition 保留已有条件编号，新增由保存接口分配，删除只针对一个明确的条件。
func editDraftCondition(s *replyDraftSettings, op replyDraftAction, v string) (string, error) {
	if op.Kind == deletedDraftCondition {
		return "", errDraftAction
	}
	if op.Op == "condition_add" {
		s.Conditions = append(s.Conditions, PositionReplyCondition{Content: v, Enabled: true, Type: op.Kind})
		return "新增待确认点 · " + v, nil
	}
	i, err := strconv.Atoi(op.Key)
	if err != nil || i < 1 || i > len(s.Conditions) {
		return "", errDraftAction
	}
	c := &s.Conditions[i-1]
	if c.Type == deletedDraftCondition {
		return "", errDraftAction
	}
	switch op.Op {
	case "condition_remove":
		old := c.Content
		c.Type = deletedDraftCondition
		return "删除待确认点 · " + old, nil
	case "condition_switch":
		if v != "on" && v != "off" {
			return "", errDraftAction
		}
		c.Enabled = v == "on"
		if c.Enabled {
			return "启用待确认点 · " + c.Content, nil
		}
		return "停用待确认点 · " + c.Content, nil
	case "condition":
		if op.Kind != "" {
			c.Type = op.Kind
		}
		if op.Value != nil {
			c.Content = v
		}
		return "调整待确认点 · " + c.Content, nil
	}
	return "", errDraftAction
}

// editPhrase 通过稳定场景编号操作当前岗位的话术，正文为空、从岗位移除和恢复后台默认分别保存。
func (d *replyDraftSession) editPhrase(s *replyDraftSettings, op replyDraftAction, v string) (string, error) {
	base := slices.IndexFunc(d.Library.Phrases, func(p ReplyPhrase) bool { return p.ID == op.Key && !p.Deleted })
	idx := slices.IndexFunc(s.Overrides, func(p ReplyPhrase) bool { return p.ID == op.Key })
	var p ReplyPhrase
	if base >= 0 {
		p = d.Library.Phrases[base]
	}
	if idx >= 0 {
		p = s.Overrides[idx]
	}
	if op.Op == "phrase_reset" {
		if base < 0 {
			return "", errDraftAction
		}
		if idx >= 0 {
			s.Overrides = slices.Delete(s.Overrides, idx, idx+1)
		}
		return "恢复默认 · " + d.Library.Phrases[base].Title, nil
	}
	if op.Op == "phrase_add" {
		if op.Value == nil {
			return "", errDraftAction
		}
		p = ReplyPhrase{ID: "job_" + newAutoReplyErrorID()}
		idx = -1
	} else if p.ID == "" || p.Deleted {
		return "", newAutoReplyValidationError("这条话术已移除或不存在，请核对场景，也可以先恢复默认。")
	}
	label := "修改话术"
	if op.Op == "phrase_remove" {
		p = deletedReplyPhrase(p, p)
		label = "移除话术"
	} else {
		if op.Op == "phrase_add" {
			label = "新增话术"
		}
		if op.Title != "" {
			p.Title = op.Title
		}
		if op.Scene != "" {
			p.Scene = op.Scene
		}
		if op.Category != "" {
			p.Category = op.Category
		}
		if op.Value != nil {
			p.Content = v
		}
		if op.Value == nil && op.Title == "" && op.Scene == "" && op.Category == "" {
			return "", errDraftAction
		}
	}
	if idx >= 0 {
		s.Overrides[idx] = p
	} else {
		s.Overrides = append(s.Overrides, p)
	}
	if !p.Deleted {
		label += " · " + p.Title + " → " + firstNonEmpty(p.Content, "留空不发")
	} else {
		label += " · " + p.Title
	}
	return label, nil
}
