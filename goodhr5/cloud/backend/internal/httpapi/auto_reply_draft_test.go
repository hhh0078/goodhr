// 本文件验证对话草稿与手填共用的校验和保存，覆盖全部默认话术、公司和多平台岗位。
package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// newDraftFixture 在独立测试库中还原两个公司、三个岗位和前端未保存的编辑内容。
func newDraftFixture(t *testing.T) (editableFactFixture, *AutoReplyService, *replyDraftSession) {
	t.Helper()
	f, s, _ := newQuestionMailFixture(t)
	ctx := context.Background()
	if _, err := f.db.Exec(`ALTER TABLE positions ADD COLUMN IF NOT EXISTS is_open BOOLEAN DEFAULT true,ADD COLUMN IF NOT EXISTS automation_configured BOOLEAN DEFAULT true,ADD COLUMN IF NOT EXISTS ai_config JSONB DEFAULT '{}';
 UPDATE positions SET platform_id='boss', name='开发工程师'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE system_configs SET config_value=$1 WHERE config_key=$2", initialAutoReplyLibrary, autoReplyLibraryKey); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO positions(user_id,name,platform_id) VALUES($1,'财务专员','boss'),($1,'英语老师','liepin')", f.user); err != nil {
		t.Fatal(err)
	}
	a, err := f.store.GetCompanyProfile(ctx, f.tenant, f.company)
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.store.SaveCompanyProfile(ctx, f.tenant, "fact-hr@example.test", CompanyProfile{Name: "演示分部", Address: "北区"})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Jobs    []replyWorkspaceJob
		Library autoReplyLibrary
	}
	raw := runReplyAction(t, s.Workspace, "GET", "/api/auto-reply/workspace?details=1", nil, 200)
	if err := json.Unmarshal([]byte(raw), &out); err != nil || len(out.Jobs) != 3 || len(out.Library.Phrases) != 15 {
		t.Fatalf("读取设置失败 %v %d %d", err, len(out.Jobs), len(out.Library.Phrases))
	}
	d := &replyDraftSession{Admin: true, Library: out.Library, Input: replyDraftInput{Focus: f.pos, Company: a.ID, Platform: "boss", Companies: []replyDraftCompany{
		{ID: a.ID, Name: "演示科技", Address: "示例地址", Contact: "人事部", Overview: "软件服务", Extra: "可远程", Updated: a.UpdatedAt.Format(time.RFC3339Nano)},
		{ID: b.ID, Name: b.Name, Address: b.Address, Updated: b.UpdatedAt.Format(time.RFC3339Nano)},
	}}}
	for _, name := range []string{"开发工程师", "财务专员", "英语老师"} {
		for _, j := range out.Jobs {
			if j.Name == name {
				j.Enabled = j.Platform == "boss"
				j.Company = a.ID
				j.FAQ = map[string]string{}
				j.Settings.Overrides = []ReplyPhrase{}
				if !j.Enabled {
					j.Company = b.ID
				}
				d.Jobs = append(d.Jobs, j)
			}
		}
	}
	j := &d.Jobs[0]
	j.FAQ = map[string]string{"rest": "单休", "custom:能带宠物吗？": "暂时不能"}
	j.Settings.Description = "软件开发"
	j.Settings.Conditions = []PositionReplyCondition{{Type: "confirm", Enabled: true, Content: "接受出差"}, {Type: "bonus", Enabled: true, Content: "有驾照"}}
	d.Jobs[1].FAQ["rest"] = "大小周"
	return f, s, d
}

// saveTestDraft 用工作台接口提交草稿，重放旧版本必须失败，并逐个重新查询岗位。
func saveTestDraft(t *testing.T, f editableFactFixture, s *AutoReplyService, d *replyDraftSession) []PositionAutoReplyConfig {
	t.Helper()
	body := replyWorkspaceSave{Platform: "boss", OtherPlatforms: []string{"liepin"}, Companies: d.Input.Companies}
	for i := range d.Jobs {
		j := &d.Jobs[i]
		body.Jobs = append(body.Jobs, replyWorkspaceChange{ID: j.ID, Enabled: &j.Enabled, Company: j.Company, Version: &j.Version, FAQ: j.FAQ, Settings: j.Settings, RebindFrom: f.company})
	}
	const path = "/api/auto-reply/workspace"
	runReplyAction(t, s.Workspace, "PUT", path, body, 200)
	runReplyAction(t, s.Workspace, "PUT", path, body, 409)
	var result []PositionAutoReplyConfig
	for _, j := range d.Jobs {
		cfg, err := f.store.GetPositionAutoReplyConfig(context.Background(), f.tenant, j.ID)
		if err != nil || cfg.Enabled != j.Enabled || cfg.Version != j.Version+1 || cfg.PositionDescription != j.Settings.Description || cfg.PollIntervalSeconds != j.Settings.Interval || cfg.MaxThreadsPerCheckpoint != j.Settings.Limit || len(cfg.Conditions) != len(j.Settings.Conditions) {
			t.Fatalf("重新读取 %s 失败 %v %+v", j.Name, err, cfg)
		}
		for k, v := range j.FAQ {
			if cfg.FAQ[k] != v {
				t.Fatal(k, v, cfg.FAQ)
			}
		}
		result = append(result, cfg)
	}
	return result
}

// TestDraftWorkspaceRoundTrip 验证选择范围、顺序删除、话术和新增公司归属可以原子保存。
func TestDraftWorkspaceRoundTrip(t *testing.T) {
	f, s, d := newDraftFixture(t)
	_, err := d.apply(`{"actions":[{"op":"faq","target":"selected","key":"rest","value":"双休"},{"op":"condition_remove","target":"J1","key":"1"},{"op":"condition_remove","target":"J1","key":"2"},{"op":"company_add","value":"第三家公司"},{"op":"bind","target":"J3","value":"new"},{"op":"phrase","target":"J1","key":"greeting","value":"你好，方便聊聊吗？"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	cfg := saveTestDraft(t, f, s, d)
	if cfg[1].FAQ["rest"] != "双休" || len(cfg[0].Conditions) != 0 || len(cfg[0].PhraseOverrides) != 1 || cfg[2].CompanyProfileID == "" || cfg[2].CompanyProfileID == d.Jobs[2].Company {
		t.Fatal("保存结果不符合草稿")
	}
}

// TestDraftReject 验证不明操作、非管理员、无权岗位和同名目标不能被模型猜测。
func TestDraftReject(t *testing.T) {
	d := replyDraftSession{Input: replyDraftInput{Companies: []replyDraftCompany{{ID: "1", Name: "公司"}}}, Jobs: []replyWorkspaceJob{{ID: "a", Name: "同名"}, {ID: "b", Name: "同名"}}}
	for _, action := range []string{`{"op":"company_remove","target":"C1"}`, `{"op":"faq","target":"J1","key":"hours","value":"九点"}`, `{"op":"start","target":"J4"}`, `{"op":"send","target":"all"}`, `{"op":"save","sql":"invalid"}`} {
		if _, err := d.apply(`{"actions":[` + action + `]}`); err == nil {
			t.Fatal(action)
		}
	}
}

// TestDraftAssistantHTTP 从接口到模型响应验证不写库、不透传私有字段、拒绝过期和未知目标。
func TestDraftAssistantHTTP(t *testing.T) {
	f, s, d := newDraftFixture(t)
	store := NewMemoryAIConfigStore()
	if _, err := store.SaveUserConfig("fact-hr@example.test", AIConfig{Enabled: true, BaseURL: "https://ai.example.test", APIKey: "example", Model: "mock"}); err != nil {
		t.Fatal(err)
	}
	s.ai = NewAIConfigService(s.auth, store, s.systemConfigs)
	calls := 0
	s.ai.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		b, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(b), "json_object") || strings.Contains(string(b), f.pos) || !strings.Contains(string(b), "自定义问题") || !strings.Contains(string(b), "开发工程师") {
			t.Fatal("模型上下文不完整或包含岗位原始编号")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"{\"actions\":[{\"op\":\"faq\",\"target\":\"J1\",\"key\":\"rest\",\"value\":\"双休\"}]}"}}]}`))}, nil
	})
	for i := range d.Jobs {
		j := &d.Jobs[i]
		d.Input.Jobs = append(d.Input.Jobs, replyWorkspaceChange{ID: j.ID, Enabled: &j.Enabled, Company: j.Company, Version: &j.Version, FAQ: j.FAQ, Settings: j.Settings})
	}
	const path = "/api/auto-reply/workspace/assistant"
	d.Input.Text = "开发工程师改成双休"
	raw := runReplyAction(t, s.WorkspaceAssistant, "POST", path, d.Input, 200)
	if !strings.Contains(raw, "双休") {
		t.Fatal(raw)
	}
	d.Input.Jobs[0].ID = "other"
	runReplyAction(t, s.WorkspaceAssistant, "POST", path, d.Input, 409)
	cfg, err := f.store.GetPositionAutoReplyConfig(context.Background(), f.tenant, f.pos)
	if err != nil || len(cfg.FAQ) != 0 || cfg.Version != 1 || calls != 1 {
		t.Fatal("对话不应写库，越权请求不应访问模型", err, calls)
	}
}

// TestDraftAllPhrases 校验每一个场景都可以单独改写、静默、移除并恢复，其他场景不受影响。
func TestDraftAllPhrases(t *testing.T) {
	lib, err := parseAutoReplyLibrary(initialAutoReplyLibrary)
	if err != nil || len(lib.Phrases) != 15 {
		t.Fatal(err, len(lib.Phrases))
	}
	for _, base := range lib.Phrases {
		t.Run(base.ID, func(t *testing.T) {
			d := replyDraftSession{Library: lib, Jobs: []replyWorkspaceJob{{ID: "j", Name: "测试", FAQ: map[string]string{}, Settings: &replyDraftSettings{Interval: 5, Limit: 3}}}}
			for _, step := range []struct{ op, body string }{{"phrase", "测试内容"}, {"phrase", ""}, {"phrase_remove", ""}, {"phrase_reset", ""}} {
				plan := replyDraftPlan{Actions: []replyDraftAction{{Op: step.op, Target: "J1", Key: base.ID, Value: &step.body}}}
				raw, _ := json.Marshal(plan)
				if _, e := d.apply(string(raw)); e != nil {
					t.Fatal(e)
				}
				list := d.Jobs[0].Settings.Overrides
				if step.op == "phrase_reset" {
					if len(list) != 0 {
						t.Fatal(list)
					}
					continue
				}
				if len(list) != 1 || list[0].ID != base.ID || list[0].Content != step.body || list[0].Deleted != (step.op == "phrase_remove") {
					t.Fatal(step, list)
				}
			}
		})
	}
}

// TestDraftCompanyRollback 一处岗位版本冲突时撤销本次全部公司改动，不能影响其他人。
func TestDraftCompanyRollback(t *testing.T) {
	f, s, d := newDraftFixture(t)
	const path = "/api/auto-reply/workspace"
	body := replyWorkspaceSave{Platform: "boss", Companies: d.Input.Companies[:1]}
	d.Input.Companies[0].Name = "不应写入"
	for i := 0; i < 2; i++ {
		j := &d.Jobs[i]
		body.Jobs = append(body.Jobs, replyWorkspaceChange{ID: j.ID, Enabled: &j.Enabled, Company: j.Company, Version: &j.Version, FAQ: j.FAQ, Settings: j.Settings})
	}
	d.Jobs[1].Version++
	runReplyAction(t, s.Workspace, "PUT", path, body, 409)
	company, err := f.store.GetCompanyProfile(context.Background(), f.tenant, f.company)
	if err != nil || company.Name == "不应写入" {
		t.Fatal(err, company.Name)
	}
}

// TestDraftPreview 验证试答使用新草稿里的公司和岗位说明，未保存前不写入已有资料。
func TestDraftPreview(t *testing.T) {
	f, s, _ := newDraftFixture(t)
	store := NewMemoryAIConfigStore()
	if _, err := store.SaveUserConfig("fact-hr@example.test", AIConfig{Enabled: true, BaseURL: "https://ai.example.test", APIKey: "example", Model: "mock"}); err != nil {
		t.Fatal(err)
	}
	s.ai = NewAIConfigService(s.auth, store, s.systemConfigs)
	s.ai.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(raw), "新公司地址") || !strings.Contains(string(raw), "草稿工作内容") {
			t.Fatal("试答没有读取当前草稿")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"还没确定"}}]}`))}, nil
	})
	body := map[string]any{"question": "在哪上班？", "version": 1, "faq_answers": map[string]string{}, "company_profile_id": "new_demo", "profile": replyDraftCompany{ID: "new_demo", Name: "测试", Address: "新公司地址"}, "position_description": "草稿工作内容"}
	runReplyAction(t, s.Position, "POST", "/api/auto-reply/positions/"+f.pos+"/preview", body, 200)
	cfg, err := f.store.GetPositionAutoReplyConfig(context.Background(), f.tenant, f.pos)
	if err != nil || cfg.Version != 1 || cfg.CompanyProfileID != f.company {
		t.Fatal(err, cfg.Version)
	}
}
