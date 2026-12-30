// 本文件验证 JD 的原文提取、只读识别、同名复用保护和新建岗位的事务边界。
package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestReplyJDFields 核对全部常见问答、共享资料、同义字段、否定词、缺失和重复项。
func TestReplyJDFields(t *testing.T) {
	jd := "岗位名称：课程顾问\n公司名称：演示教育\n公司地址：北区\n公司简介：课程研发\n公开联系方式：前台\n"
	for _, f := range replyFAQKeys {
		jd += f[1] + "：示例" + f[0] + "；"
	}
	got, err := parseReplyJD("{}", jd)
	if err != nil || got.Name != "课程顾问" || len(got.Company) != 4 || len(got.Answers) != 15 {
		t.Fatal(got, err)
	}
	for _, f := range replyFAQKeys {
		if !strings.Contains(got.Answers[f[0]], "示例"+f[0]) {
			t.Fatal(f, got)
		}
	}
	jd = "设计师，不包住，不双休，底薪15000，有作品集优先。\n公司地址：高新区\n工作地点：西区\n五险一金：转正后缴纳"
	got, err = parseReplyJD(`{"name":"设计师","company":{"name":"虚构企业","extra_info":"编的"},"faq_answers":{"meals":"包住","rest":"双休","pay":"5000","bogus":"设计师","holiday":"法定休息"},"conditions":[{"content":"有作品集","type":"required","source":"有作品集优先"},{"content":"有作品集","type":"bonus"},{"content":"能出差","type":"confirm"}]}`, jd)
	if err != nil || got.Name != "设计师" || len(got.Company) != 1 || got.Company["address"] != "高新区" || len(got.Answers) != 2 || !strings.Contains(got.Answers["location"], "西区") || len(got.Conditions) != 1 || got.Conditions[0].Type != "bonus" {
		t.Fatal(got, err)
	}
	if _, err = parseReplyJD("not json", jd); err == nil {
		t.Fatal("无效响应不得写入")
	}
}

// TestReplyJDAPI 验证识别不写库，新建默认不启动，重复、失败及未开放平台均不残留岗位或公司。
func TestReplyJDAPI(t *testing.T) {
	f, s, _ := newDraftFixture(t)
	server := &Server{autoReply: s}
	if _, err := f.db.Exec("ALTER TABLE positions ADD COLUMN IF NOT EXISTS common_config JSONB DEFAULT '{}'"); err != nil {
		t.Fatal(err)
	}
	store := NewMemoryAIConfigStore()
	if _, err := store.SaveUserConfig("fact-hr@example.test", AIConfig{Enabled: true, BaseURL: "https://ai.example.test", APIKey: "demo", Model: "mock"}); err != nil {
		t.Fatal(err)
	}
	s.ai = NewAIConfigService(s.auth, store, s.systemConfigs)
	calls := 0
	s.ai.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		b, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(b), "json_object") || !strings.Contains(string(b), "课程顾问") || strings.Contains(string(b), "开发工程师") {
			t.Error("只发送当前JD")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"{\"name\":\"课程顾问\",\"faq_answers\":{\"rest\":\"周末双休\"}}"}}]}`))}, nil
	})
	path := "/api/auto-reply/workspace/jd"
	runReplyAction(t, server.replyJD, "POST", path, map[string]string{"jd": " "}, 400)
	jd := "课程顾问，周末双休，需要有授课经验。"
	raw := runReplyAction(t, server.replyJD, "POST", path, map[string]string{"jd": jd}, 200)
	var count int
	if err := f.db.QueryRow("SELECT count(*) FROM positions").Scan(&count); err != nil || count != 3 || calls != 1 || !strings.Contains(raw, "周末双休") {
		t.Fatal(err, raw, count)
	}
	in := newReplyJD{Name: "开 发工程师 ", Platform: "boss", Company: "new_demo", Profile: &replyDraftCompany{ID: "new_demo", Name: "教学中心"}, JD: jd, Answers: map[string]string{"rest": "周末双休"}, Conditions: []PositionReplyCondition{{Type: "required", Content: "有授课经验", Enabled: true}}}
	runReplyAction(t, server.replyJD, "PUT", path, in, 400)
	in.Platform = "51job"
	runReplyAction(t, server.replyJD, "PUT", path, in, 403)
	in.Platform = "boss"
	in.Name = "课程顾问"
	in.Conditions[0].Type = "unknown"
	runReplyAction(t, server.replyJD, "PUT", path, in, 400)
	if err := f.db.QueryRow("SELECT count(*) FROM tenant_company_profiles WHERE name='教学中心'").Scan(&count); err != nil || count != 0 {
		t.Fatal("公司应回滚", err, count)
	}
	in.Conditions[0].Type = "required"
	var out struct {
		ID string `json:"position_id"`
	}
	raw = runReplyAction(t, server.replyJD, "PUT", path, in, 200)
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out.ID == "" {
		t.Fatal(raw, err)
	}
	runReplyAction(t, server.replyJD, "PUT", path, in, 400)
	cfg, err := f.store.GetPositionAutoReplyConfig(context.Background(), f.tenant, out.ID)
	if err != nil || cfg.Enabled || cfg.PositionDescription != jd || cfg.FAQ["rest"] != "周末双休" || len(cfg.Conditions) != 1 || cfg.CompanyProfileID == "" {
		t.Fatal(cfg, err)
	}
	if err = f.db.QueryRow("SELECT count(*) FROM positions WHERE common_config->>'greeting_pending'='true' AND user_id=$1 AND ai_config->>'position_requirement'=$2", f.user, jd).Scan(&count); err != nil || count != 1 {
		t.Fatal("岗位待配置标记或归属错误", err, count)
	}
	in.Platform = "liepin"
	in.Company = cfg.CompanyProfileID
	in.Profile = nil
	runReplyAction(t, server.replyJD, "PUT", path, in, 200)
}

// TestReplyJDGreetingBoundary 对仅配置自动回复的岗位，禁止误打招呼，允许原有的自动回复启动检查。
func TestReplyJDGreetingBoundary(t *testing.T) {
	server := mustNewServer(t)
	routes := server.Routes()
	email := "jd-test@example.com"
	token := loginForTest(t, routes, email)
	bindPositionDeviceForTest(t, routes, token)
	id := createPositionWithConfigForTest(t, routes, token, "JD 岗位", `{"greeting_pending":true}`)
	path := "/api/positions/" + id + "/start"
	resp := postPositionExecutionForTest(t, routes, token, path, `{"quota_version":1,"task_type":"greeting","machine_id":"`+positionTestMachineID+`"}`)
	if resp.Code != 409 || positionStartErrorCodeForTest(t, resp) != "GREETING_CONFIGURATION_REQUIRED" {
		t.Fatal("未配置的打招呼被放行", resp.Code)
	}
	resp = postPositionExecutionForTest(t, routes, token, path, `{"quota_version":1,"task_type":"auto_reply","machine_id":"`+positionTestMachineID+`"}`)
	if resp.Code != 200 {
		t.Fatal("自动回复不应依赖招呼设置", resp.Code, resp.Body.String())
	}
}

// TestReplyJDMixedPriority 一句含两种优先级时，将明确的要求和加分项分开。
func TestReplyJDMixedPriority(t *testing.T) {
	jd := "大专及以上学历，有教培行业经验优先。"
	got, err := parseReplyJD(`{"conditions":[{"type":"required","content":"大专及以上学历","source":"大专及以上学历，有教培行业经验优先。"},{"type":"required","content":"有教培行业经验","source":"大专及以上学历，有教培行业经验优先。"}]}`, jd)
	if err != nil || len(got.Conditions) != 2 || got.Conditions[0].Type != "required" || got.Conditions[1].Type != "bonus" {
		t.Fatal(got, err)
	}
}

// TestReplyJDQuestionBoundaries 验证一个带标签的字段后紧接无关句子时，不扩大模型引用或兜底结果。
func TestReplyJDQuestionBoundaries(t *testing.T) {
	jd := "工作地点：南区摄影棚。总部在东莞，面试时间待定。\n到岗时间:体检合格后3天内。须能看懂装配图，需接受站立作业。"
	for _, raw := range []string{
		"{}",
		`{"faq_answers":{"location":"南区摄影棚","start":"体检合格后3天内"}}`,
		`{"faq_answers":{"location":"南区摄影棚。总部在东莞，面试时间待定。","start":"体检合格后3天内。须能看懂装配图，需接受站立作业。"}}`,
	} {
		x, err := parseReplyJD(raw, jd)
		if err != nil || !strings.HasSuffix(x.Answers["location"], "南区摄影棚") || !strings.HasSuffix(x.Answers["start"], "体检合格后3天内") {
			t.Fatal(raw, x, err)
		}
	}
}

// TestReplyJDShiftAndArrival 区分节日排班、日常加班，以及可协商到岗和明确强制期限。
func TestReplyJDShiftAndArrival(t *testing.T) {
	raw := `{"faq_answers":{"overtime":"节假日活动期间需要值班，值班后可调休","holiday":"节假日活动期间需要值班，值班后可调休"},"conditions":[{"type":"required","content":"两周内入职","source":"两周内入职"}]}`
	for _, tc := range []struct{ jd, want string }{
		{"录用后可在两周内入职。", "confirm"},
		{"必须在两周内入职。", "required"},
		{"需要在两周内入职。", "required"},
		{"无须在两周内入职。", "confirm"},
	} {
		x, err := parseReplyJD(raw, "节假日活动期间需要值班，值班后可调休。"+tc.jd)
		if err != nil || x.Answers["holiday"] == "" || x.Answers["overtime"] != "" || len(x.Conditions) != 1 || x.Conditions[0].Type != tc.want {
			t.Fatal(tc, x, err)
		}
	}
	for _, answer := range []string{"平时不加班，节假日轮班", "大促加班，节假日另调休", "加班自愿，按小时结算"} {
		x, err := parseReplyJD(`{"faq_answers":{"overtime":"`+answer+`"}}`, answer)
		if err != nil || x.Answers["overtime"] != answer {
			t.Fatal(x, err)
		}
	}
}

// TestReplyJDMaterialRequest 验证简历附件缺项补回、去重与排除明确不需要和受保护的内容。
func TestReplyJDMaterialRequest(t *testing.T) {
	jd := "简历请附近期项目说明。投递简历无需附上作品集。简历请附上年龄和婚育状况。"
	for _, raw := range []string{"{}", `{"conditions":[{"type":"confirm","content":"近期项目说明","source":"简历请附近期项目说明"}]}`} {
		x, err := parseReplyJD(raw, jd)
		if err != nil || len(x.Conditions) != 1 || !strings.Contains(x.Conditions[0].Content, "近期项目说明") || x.Conditions[0].Type != "confirm" {
			t.Fatal(x, err)
		}
	}
}

// TestReplyJDSharedNegation 检查并列福利中的共同否定和有例外时的原文保留。
func TestReplyJDSharedNegation(t *testing.T) {
	for _, tc := range []struct {
		text string
		want map[string]string
	}{
		{"不提供社保、公积金、食宿和通勤补贴。", map[string]string{"benefits": "不提供社保、公积金", "meals": "不提供食宿", "commute": "不提供通勤补贴"}},
		{"不提供住宿和班车，但晚班可报销。", map[string]string{"commute": "不提供住宿和班车，但晚班可报销。"}},
	} {
		raw, _ := json.Marshal(replyJDResult{Answers: map[string]string{"benefits": tc.text, "meals": tc.text, "commute": tc.text}})
		x, err := parseReplyJD(string(raw), tc.text)
		for key, want := range tc.want {
			if err != nil || x.Answers[key] != want {
				t.Fatal(key, x, err)
			}
		}
	}
}

// TestReplyJDNoCrossFieldLeakage 防止上班地点自动成为公司地址、截断的并列否定词变成肯定。
func TestReplyJDNoCrossFieldLeakage(t *testing.T) {
	jd := "工作地点：天府三街。总部在东莞，面试在总部。\n不提供社保、公积金、食宿和通勤补贴。"
	raw := `{"company":{"address":"东莞"},"faq_answers":{"location":"天府三街","meals":"食宿","commute":"通勤补贴"}}`
	got, err := parseReplyJD(raw, jd)
	if err != nil || got.Company["address"] != "东莞" || got.Answers["meals"] != "不提供食宿" || got.Answers["commute"] != "不提供通勤补贴" {
		t.Fatal(got, err)
	}
	got, err = parseReplyJD(`{"company":{"address":"天府三街"},"faq_answers":{"location":"天府三街"}}`, "在天府三街办公。")
	if err != nil || got.Company["address"] != "" || got.Answers["location"] != "天府三街" {
		t.Fatal(got, err)
	}
}

// TestReplyJDQualifierScope 不能为缩短回答丢掉试用期、例外、否定范围和强制条件。
func TestReplyJDQualifierScope(t *testing.T) {
	jd := "休息安排：试用期单休，转正后双休。面试另约。\n试用期不提供食宿和班车，转正后提供。\n入职后必须接受出差。"
	raw := `{"faq_answers":{"rest":"双休","meals":"试用期不提供食宿和班车，转正后提供"},"conditions":[{"type":"required","content":"必须接受出差","source":"入职后必须接受出差"}]}`
	x, err := parseReplyJD(raw, jd)
	if err != nil || x.Answers["rest"] != "试用期单休，转正后双休" || x.Answers["meals"] != "试用期不提供食宿和班车，转正后提供" || x.Answers["commute"] != "" || len(x.Conditions) != 1 || x.Conditions[0].Type != "required" {
		t.Fatal(x, err)
	}
}

// TestReplyJDPaymentUnit 防止只摘取金额时漏掉计薪单位、税前和补贴上限。
func TestReplyJDPaymentUnit(t *testing.T) {
	jd := "薪资：税前每小时26元。面试另约。\n交通补贴：每月300元封顶。"
	x, err := parseReplyJD(`{"faq_answers":{"pay":"26元","commute":"300元"}}`, jd)
	if err != nil || x.Answers["pay"] != "税前每小时26元" || x.Answers["commute"] != "每月300元封顶" {
		t.Fatal(x, err)
	}
}
