// 本文件通过真实岗位接口及本机模拟模型验证规则生成、复用、手改优先和失败降级。
package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestSavePositionKeywordRules 验证仅向模型发送岗位要求，重复保存复用规则，人工改动不会重算。
func TestSavePositionKeywordRules(t *testing.T) {
	server := mustNewServer(t)
	routes := server.Routes()
	email := "rule-test@example.com"
	token := loginForTest(t, routes, email)
	svc := server.positions
	cfg := NewMemoryAIConfigStore()
	_, _ = cfg.SaveUserConfig(email, AIConfig{Enabled: true, BaseURL: "https://example.invalid/v1", APIKey: "fixture", Model: "fixture"})
	svc.aiConfigStore = cfg
	calls := 0
	source := "必须同时包含光刻、刻蚀，排除销售"
	answer := `{"mode":"keyword","keywords":["光刻","刻蚀"],"exclude_keywords":["销售"],"is_and_mode":true}`
	svc.modeAI.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 2 || body.Messages[1].Content != source {
			t.Fatal("意图分析只能发送岗位要求")
		}
		payload, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer}}}})
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(string(payload)))}, nil
	})}
	id := ""
	save := func(selection string, terms, exclude []string) Position {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"id": id, "name": "不应送进模型", "platform_id": "boss", "ai_config": map[string]any{"position_requirement": source}, "keywords": terms, "exclude_keywords": exclude, "keyword_config": map[string]any{"selection": selection}})
		res := postPositionExecutionForTest(t, routes, token, "/api/positions", string(payload))
		if res.Code != 200 {
			t.Fatalf("保存失败 %d %s", res.Code, res.Body)
		}
		var response struct {
			Position struct {
				ID               string         `json:"id"`
				RequiresRecreate bool           `json:"requires_recreate"`
				Common           map[string]any `json:"common_config"`
			} `json:"position"`
		}
		if json.Unmarshal(res.Body.Bytes(), &response) != nil || response.Position.RequiresRecreate {
			t.Fatal("新规则被误判为历史配置")
		}
		id = response.Position.ID
		p, err := svc.store.PositionByID("", email, id, false)
		if err != nil || p.CommonConfig["mode_default"] != response.Position.Common["mode_default"] {
			t.Fatal("岗位回显与存储不一致", err)
		}
		return p
	}
	for range 2 {
		p := save("auto", []string{"不可信缓存"}, nil)
		if p.CommonConfig["mode_default"] != "keyword" || !p.IsAndMode || strings.Join(p.Keywords, ",") != "光刻,刻蚀" || strings.Join(p.ExcludeKeywords, ",") != "销售" || calls != 1 {
			t.Fatalf("自动生成或复用失败 %v %+v", calls, p)
		}
	}
	source = "需要综合评估三年经验"
	answer = `{"mode":"ai","keywords":[],"exclude_keywords":[],"is_and_mode":false}`
	for range 2 {
		p := save("auto", nil, nil)
		if p.CommonConfig["mode_default"] != "ai" || len(p.Keywords)+len(p.ExcludeKeywords) > 0 || calls != 2 {
			t.Fatalf("AI 模式不应保留旧规则或重复调用，%d %+v", calls, p)
		}
	}
	p := save("keyword", []string{"Spring Boot", "spring boot"}, []string{"实习"})
	if calls != 2 || p.IsAndMode || len(p.Keywords) != 1 || p.Keywords[0] != "Spring Boot" || p.CommonConfig["mode_default"] != "keyword" {
		t.Fatal("手动规则丢失")
	}
	if p := save("ai", p.Keywords, p.ExcludeKeywords); calls != 2 || p.CommonConfig["mode_default"] != "ai" || len(p.Keywords) != 0 {
		t.Fatal("手动 AI 模式被覆盖")
	}
	for _, bad := range []string{`{"mode":"keyword","keywords":["瞎编"],"exclude_keywords":[],"is_and_mode":true}`, `{"mode":"keyword","keywords":[],"exclude_keywords":[]}`, `not json`} {
		before := calls
		answer = bad
		if p := save("auto", nil, nil); p.CommonConfig["mode_default"] != "ai" || p.KeywordConfig["analyzed"] != false || len(p.Keywords) > 0 || calls <= before {
			t.Fatal("损坏的生成结果不能影响筛选")
		}
	}

}

// TestInvalidManualRules 验证空规则及全角、大小写冲突不能变成无条件通过。
func TestInvalidManualRules(t *testing.T) {
	for _, p := range []Position{{}, {Keywords: []string{"　"}}, {Keywords: []string{"ＳＰＣ"}, ExcludeKeywords: []string{"spc"}}} {
		if validateKeywordLists(&p, "") == nil {
			t.Fatal("无效规则未拒绝")
		}
	}
}
