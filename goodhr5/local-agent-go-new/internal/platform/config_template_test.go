// Package platform 文件作用：验证四个平台本地 JSON 可以解析成统一强类型运行配置。
package platform

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// TestBossDetailUsesBothFrameLayouts 验证详情正文与截图兼容并列和内嵌框架，清理探测不依赖正文加载。
func TestBossDetailUsesBothFrameLayouts(t *testing.T) {
	cfg, err := LoadConfig("boss")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"candidate.detail", "candidate.detail_screenshot"} {
		spec := cfg.Selectors[key]
		if len(spec.Frames) != 1 || len(spec.Frames[0].Selectors) == 0 || !strings.Contains(spec.Frames[0].Selectors[0].Value, "c-resume/") || strings.Contains(spec.Frames[0].Selectors[0].Value, "recommendFrame") {
			t.Fatalf("%s 仍在推荐 iframe 内找详情：%+v", key, spec)
		}
		if len(spec.FrameFallbacks) != 1 || len(spec.FrameFallbacks[0]) != 2 ||
			!strings.Contains(spec.FrameFallbacks[0][0].Selectors[0].Value, "recommendFrame") ||
			!strings.Contains(spec.FrameFallbacks[0][1].Selectors[0].Value, "c-resume/") {
			t.Fatalf("%s 缺少推荐列表内嵌详情路径：%+v", key, spec.FrameFallbacks)
		}
	}
	dialog := cfg.Selectors["candidate.detail_dialog"]
	if len(dialog.Frames) != 0 || len(dialog.Target.Selectors) == 0 || !strings.Contains(dialog.Target.Selectors[0].Value, "iframe") {
		t.Fatalf("弹窗关闭判断必须从主页面检查框架本身：%+v", dialog)
	}
	if len(dialog.FrameFallbacks) != 1 || len(dialog.FrameFallbacks[0]) != 1 || !strings.Contains(dialog.FrameFallbacks[0][0].Selectors[0].Value, "recommendFrame") {
		t.Fatal("弹窗清理缺少内嵌框架路径")
	}
}

// TestBossDetailCloseUsesOuterContainerAndLegacyFallbacks 验证关闭优先定位外层简历弹窗，并保留旧详情框架与旧按钮。
func TestBossDetailCloseUsesOuterContainerAndLegacyFallbacks(t *testing.T) {
	cfg, err := LoadConfig("boss")
	if err != nil {
		t.Fatal(err)
	}
	spec := cfg.Selectors["candidate.detail_close"]
	if len(spec.Frames) != 1 || len(spec.Frames[0].Selectors) != 1 || spec.Frames[0].Selectors[0].Value != "iframe[name='recommendFrame']" {
		t.Fatalf("关闭按钮必须优先在推荐框架内、简历正文框架外查找：%+v", spec.Frames)
	}
	wantPaths := [][]string{
		{"iframe[src*='/web/frame/c-resume/']:visible"},
		{"iframe[name='recommendFrame']", "iframe[src*='/web/frame/c-resume/']:visible"},
	}
	if len(spec.FrameFallbacks) != len(wantPaths) {
		t.Fatalf("关闭按钮必须保留两种旧详情框架路径：%+v", spec.FrameFallbacks)
	}
	for pathIndex, wantPath := range wantPaths {
		path := spec.FrameFallbacks[pathIndex]
		if len(path) != len(wantPath) {
			t.Fatalf("旧详情框架路径 %d 层级不正确：%+v", pathIndex, path)
		}
		for groupIndex, want := range wantPath {
			if len(path[groupIndex].Selectors) != 1 || path[groupIndex].Selectors[0].Value != want {
				t.Fatalf("旧详情框架路径 %d 第 %d 层不正确：%+v", pathIndex, groupIndex, path[groupIndex])
			}
		}
	}
	wantTargets := []string{".lib-standard-resume .close-btn:visible", ".resume-custom-close", ".boss-popup__close"}
	if len(spec.Target.Selectors) != len(wantTargets) {
		t.Fatalf("关闭按钮必须保留当前外层按钮和两个旧按钮：%+v", spec.Target.Selectors)
	}
	for index, want := range wantTargets {
		if spec.Target.Selectors[index].Type != "css" || spec.Target.Selectors[index].Value != want {
			t.Fatalf("关闭按钮顺序 %d 不正确：%+v", index, spec.Target.Selectors[index])
		}
	}
	if spec.State != "visible" || spec.TimeoutMS != 1500 {
		t.Fatalf("关闭按钮必须保持可见状态检查和统一等待期限：%+v", spec)
	}
}

// TestPlatformConfigTemplates 验证四个平台模板的必需字段和选择器集合。
func TestPlatformConfigTemplates(t *testing.T) {
	for _, platformID := range []string{"boss", "zhaopin", "liepin", "hliepin"} {
		t.Run(platformID, func(t *testing.T) {
			content, err := os.ReadFile(filepath.Join(platformID, "config.json"))
			if err != nil {
				t.Fatalf("读取平台配置失败：%v", err)
			}
			var cfg model.Config
			if err = json.Unmarshal(content, &cfg); err != nil {
				t.Fatalf("解析平台配置失败：%v", err)
			}
			if cfg.ID != platformID || cfg.EntryURL == "" {
				t.Fatalf("平台基础字段不完整：id=%s entry_url=%s", cfg.ID, cfg.EntryURL)
			}
			if len(cfg.Selectors) == 0 || len(cfg.CandidateFields) == 0 {
				t.Fatalf("平台选择器集合为空")
			}
			if platformID == "zhaopin" &&
				(!cfg.Behavior.DirectPositionSelection || !cfg.Behavior.SelectFirstPositionResult) {
				t.Fatal("智联必须保留每次直接选择第一条岗位结果的旧版规则")
			}
			assertRequiredSelectors(t, platformID, cfg)
			assertLegacyCandidateFields(t, platformID, cfg)
			assertConfigComments(t, content)
		})
	}
}

// TestLoadConfigUsesLocalZhaopinSelectors 验证运行时直接加载旧版已经验证过的智联本地选择器。
func TestLoadConfigUsesLocalZhaopinSelectors(t *testing.T) {
	cfg, err := LoadConfig("zhaopin")
	if err != nil {
		t.Fatalf("读取智联本地配置失败：%v", err)
	}
	expected := map[string]string{
		"position.open":      "a[zp-stat-id='talent_more_jobs']",
		"position.input":     ".job-side-selector__filter input",
		"position.item":      ".job-side-selector__item",
		"position.item_text": ".job-side-selector__title",
		"position.panel":     ".job-side-selector",
	}
	for key, value := range expected {
		selector, ok := cfg.Selectors[key]
		if !ok || len(selector.Target.Selectors) == 0 || selector.Target.Selectors[0].Value != value {
			t.Errorf("智联本地选择器不正确：key=%s selector=%+v", key, selector)
		}
	}
	avatar := cfg.ConversationFields["avatar_url"]
	if avatar.ReadAttribute != "src" || len(avatar.Target.Selectors) != 1 ||
		avatar.Target.Selectors[0].Value != ".km-list-item__avatar img.km-image__inner" {
		t.Fatalf("智联联系人头像读取配置不正确：%+v", avatar)
	}
}

// TestLoadConfigUsesSafeZhaopinCandidateActions 验证智联详情入口与大、小屏打招呼按钮完全分离。
func TestLoadConfigUsesSafeZhaopinCandidateActions(t *testing.T) {
	cfg, err := LoadConfig("zhaopin")
	if err != nil {
		t.Fatalf("读取智联本地配置失败：%v", err)
	}
	detail := cfg.Selectors["candidate.open_target"]
	if len(detail.Target.Selectors) != 1 ||
		detail.Target.Selectors[0].Value != ".talent-basic-info__name--inner" {
		t.Fatalf("智联详情入口必须只点击候选人姓名区域：%+v", detail.Target.Selectors)
	}
	detailFallback := cfg.Selectors["candidate.open_target_fallback"]
	if len(detailFallback.Target.Selectors) != 1 ||
		detailFallback.Target.Selectors[0].Value != ".resume-item__content.resume-card-exp" {
		t.Fatalf("智联详情降级入口必须点击远离头像和操作按钮的经历区域：%+v", detailFallback.Target.Selectors)
	}
	greet := cfg.Selectors["candidate.greet"]
	if greet.Target.Text != "打招呼" || greet.Target.ExactText == nil || !*greet.Target.ExactText {
		t.Fatalf("智联打招呼按钮必须使用精确文字排除打电话按钮：%+v", greet.Target)
	}
	values := make([]string, 0, len(greet.Target.Selectors))
	for _, selector := range greet.Target.Selectors {
		values = append(values, selector.Value)
		if selector.Value == detail.Target.Selectors[0].Value || selector.Value == detailFallback.Target.Selectors[0].Value {
			t.Fatalf("智联详情入口不能混入打招呼按钮：%s", selector.Value)
		}
	}
	for _, expected := range []string{".large-screen-btn:visible", ".small-screen-btn.is-mr-16:visible"} {
		if !slices.Contains(values, expected) {
			t.Fatalf("智联打招呼选择器缺少 %q：%v", expected, values)
		}
	}
	continueAction := cfg.Selectors["candidate.continue"]
	continueValues := make([]string, 0, len(continueAction.Target.Selectors))
	for _, selector := range continueAction.Target.Selectors {
		continueValues = append(continueValues, selector.Value)
	}
	if continueAction.Target.Text != "继续沟通" || !slices.Contains(continueValues, ".large-screen-btn:visible") {
		t.Fatalf("智联大屏打招呼后必须复用原按钮打开聊天框：%+v", continueAction.Target)
	}
}

// TestLoadConfigUsesSafeBossDetailTarget 验证 Boss 点击接收鼠标事件的基础信息行，避免摘要禁用鼠标导致悬停失败或误点头像。
func TestLoadConfigUsesSafeBossDetailTarget(t *testing.T) {
	cfg, err := LoadConfig("boss")
	if err != nil {
		t.Fatalf("读取 Boss 本地配置失败：%v", err)
	}
	variants := cfg.Selectors["candidate.open_target"].Variants()
	if len(variants) != 2 {
		t.Fatalf("Boss 必须按数组保留新旧两种安全入口：%+v", variants)
	}
	for index, expected := range []string{".row:has(> .base-info.join-text-wrap)", ".base-info.join-text-wrap"} {
		if len(variants[index].Target.Selectors) != 1 || variants[index].Target.Selectors[0].Value != expected {
			t.Fatalf("Boss 第%d条详情入口应保留安全小区域：%+v", index+1, variants[index].Target.Selectors)
		}
	}
}

// TestLoadConfigIncludesBossConversationMessageSelectors 验证 Boss 首次招呼语复用当前聊天框的输入和发送控件。
func TestLoadConfigIncludesBossConversationMessageSelectors(t *testing.T) {
	cfg, err := LoadConfig("boss")
	if err != nil {
		t.Fatalf("读取 Boss 本地配置失败：%v", err)
	}
	input := cfg.Selectors["candidate.followup_input"]
	send := cfg.Selectors["candidate.followup_send"]
	if len(input.Target.Selectors) != 1 ||
		input.Target.Selectors[0].Value != ".bosschat-chat-input.chat-global-message.boss-chat-editor-input[contenteditable='true']" {
		t.Fatalf("Boss 聊天输入框选择器没有保持为当前可编辑区域：%+v", input.Target.Selectors)
	}
	if len(send.Target.Selectors) != 2 ||
		send.Target.Selectors[0].Value != ".submit-content .submit.active" ||
		send.Target.Selectors[1].Value != ".btn-send:not(.btn-disabled)" {
		t.Fatalf("Boss 发送按钮必须兼容新旧可用状态：%+v", send.Target.Selectors)
	}
	if !cfg.Behavior.MessageSendEnterFallback || !cfg.Behavior.MessageSendVerifyEmpty {
		t.Fatal("Boss 必须开启回车兜底和发送后输入框清空确认")
	}
}

// TestLoadConfigUsesUniqueHLiepinCandidateRows 验证猎聘猎头端直接定位候选人行，不再依赖页面里多个 tbody。
func TestLoadConfigUsesUniqueHLiepinCandidateRows(t *testing.T) {
	cfg, err := LoadConfig("hliepin")
	if err != nil {
		t.Fatalf("读取猎聘猎头端本地配置失败：%v", err)
	}
	selector := cfg.Selectors["candidate.item"]
	if len(selector.Parents) != 0 {
		t.Fatalf("猎聘候选人行不应该依赖不唯一的 tbody 父级：%+v", selector.Parents)
	}
	if len(selector.Target.Selectors) == 0 ||
		selector.Target.Selectors[0].Value != "tr[data-tlg-elem-id='h_pc_search_res_listcard']" {
		t.Fatalf("猎聘候选人行选择器不正确：%+v", selector.Target.Selectors)
	}
}

// TestLoadConfigUsesSafeHLiepinDetailTarget 验证猎聘猎头端只点击左侧个人信息区域打开详情，避免随机点中立即沟通。
func TestLoadConfigUsesSafeHLiepinDetailTarget(t *testing.T) {
	cfg, err := LoadConfig("hliepin")
	if err != nil {
		t.Fatalf("读取猎聘猎头端本地配置失败：%v", err)
	}
	selector := cfg.Selectors["candidate.open_target"]
	if len(selector.Target.Selectors) != 1 ||
		selector.Target.Selectors[0].Value != ".new-resume-personal" {
		t.Fatalf("猎聘详情入口必须保持为避开立即沟通按钮的左侧个人信息区域：%+v", selector.Target.Selectors)
	}
}

// TestLoadConfigMatchesHLiepinPromotionVariants 验证猎聘推广弹框同时兼容旧活动文案和新版发送成功文案。
func TestLoadConfigMatchesHLiepinPromotionVariants(t *testing.T) {
	cfg, err := LoadConfig("hliepin")
	if err != nil {
		t.Fatalf("读取猎聘猎头端本地配置失败：%v", err)
	}
	selector := cfg.Selectors["candidate.greet_promotion_modal"]
	values := make([]string, 0, len(selector.Target.Selectors))
	for _, candidate := range selector.Target.Selectors {
		if !strings.Contains(candidate.Value, ":visible") {
			t.Fatalf("推广检测不能先匹配到隐藏的旧弹框：%s", candidate.Value)
		}
		values = append(values, candidate.Value)
	}
	joined := strings.Join(values, "\n")
	for _, expected := range []string{"一键免费开聊相似候选人", "发送打招呼语", "免费开聊", ".recommend-chat-modal-title", ".imh-batch-recommend-resumes"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("猎聘推广弹框选择器缺少文案 %q：%s", expected, joined)
		}
	}
	closeSelector := cfg.Selectors["candidate.greet_promotion_close"]
	for _, parent := range closeSelector.Parents {
		for _, candidate := range parent.Selectors {
			if !strings.Contains(candidate.Value, ":visible") {
				t.Fatalf("关闭按钮不能匹配隐藏的推广弹框：%s", candidate.Value)
			}
		}
	}
}

// TestValidateTaskConfig 验证自动回复缺少真实消息配置时会在启动前明确拦截。
func TestValidateTaskConfig(t *testing.T) {
	cfg, err := LoadConfig("liepin")
	if err != nil {
		t.Fatalf("读取猎聘企业端本地配置失败：%v", err)
	}
	if err = ValidateTaskConfig(cfg, "greeting"); err != nil {
		t.Fatalf("打招呼任务不应要求消息页配置：%v", err)
	}
	messagesURL := cfg.MessagesURL
	cfg.MessagesURL = ""
	if err = ValidateTaskConfig(cfg, "auto_reply"); err == nil || !strings.Contains(err.Error(), "消息页") {
		t.Fatalf("自动回复缺少消息页时应返回明确错误：%v", err)
	}
	cfg.MessagesURL = messagesURL
	for _, key := range []string{
		"message.entry", "message.entry_unread_count",
		"message.drawer", "message.drawer_scroll",
		"message.unread_item", "message.contact_item", "message.contact_click_target",
		"message.current_name", "message.current_position", "message.current_avatar",
		"message.item", "message.history_scroll",
		"message.input", "message.send",
		"message.resume_attachment_entry", "message.attachment_preview",
		"message.attachment_download", "message.attachment_preview_close",
	} {
		selector := cfg.Selectors[key]
		delete(cfg.Selectors, key)
		err = ValidateTaskConfig(cfg, "auto_reply")
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("自动回复缺少选择器 %s 时应返回明确错误：%v", key, err)
		}
		cfg.Selectors[key] = selector
	}
	inputSelector := cfg.Selectors["message.input"]
	cfg.Selectors["message.input"] = contract.SelectorSpec{}
	if err = ValidateTaskConfig(cfg, "auto_reply"); err == nil || !strings.Contains(err.Error(), "message.input") {
		t.Fatalf("自动回复选择器目标为空时应返回明确错误：%v", err)
	}
	cfg.Selectors["message.input"] = inputSelector
	if err = ValidateTaskConfig(cfg, "auto_reply"); err != nil {
		t.Fatalf("猎聘企业端自动回复配置应该完整：%v", err)
	}
}

// TestValidateZhaopinAutoReplyAllowsNewPageDocument 验证智联只需真实附件入口即可使用新标签页文档模式。
func TestValidateZhaopinAutoReplyAllowsNewPageDocument(t *testing.T) {
	cfg, err := LoadConfig("zhaopin")
	if err != nil {
		t.Fatalf("读取智联本地配置失败：%v", err)
	}
	if cfg.Behavior.AttachmentMode != "new_page_document" {
		t.Fatalf("智联附件模式不正确：%s", cfg.Behavior.AttachmentMode)
	}
	if cfg.Behavior.AttachmentAllowedScheme == "" || cfg.Behavior.AttachmentAllowedHost == "" || cfg.Behavior.AttachmentAllowedPath == "" {
		t.Fatalf("智联新标签页附件地址白名单不完整：%+v", cfg.Behavior)
	}
	if err = ValidateTaskConfig(cfg, "auto_reply"); err != nil {
		t.Fatalf("智联新标签页附件能力已经完整，不应再被拦截：%v", err)
	}
	entry := cfg.Selectors["message.resume_attachment_entry"]
	delete(cfg.Selectors, "message.resume_attachment_entry")
	if err = ValidateTaskConfig(cfg, "auto_reply"); err == nil || !strings.Contains(err.Error(), "message.resume_attachment_entry") {
		t.Fatalf("智联缺少真实附件入口时应明确报错：%v", err)
	}
	cfg.Selectors["message.resume_attachment_entry"] = entry
	allowedHost := cfg.Behavior.AttachmentAllowedHost
	cfg.Behavior.AttachmentAllowedHost = ""
	if err = ValidateTaskConfig(cfg, "auto_reply"); err == nil || !strings.Contains(err.Error(), "attachment_allowed_host") {
		t.Fatalf("智联缺少附件允许域名时应明确报错：%v", err)
	}
	cfg.Behavior.AttachmentAllowedHost = allowedHost
	if err = ValidateTaskConfig(cfg, "greeting"); err != nil {
		t.Fatalf("智联主动打招呼不应被自动回复附件能力拦截：%v", err)
	}
}

// assertRequiredSelectors 验证旧版当前会执行的平台能力都有对应选择器模板。
func assertRequiredSelectors(t *testing.T, platformID string, cfg model.Config) {
	t.Helper()
	required := map[string][]string{
		"boss": {
			"candidate.item", "candidate.list", "candidate.open_target",
			"candidate.detail", "candidate.greet", "candidate.continue",
			"candidate.chat_modal", "candidate.chat_close", "position.open",
			"position.input", "position.item",
		},
		"zhaopin": {
			"candidate.item", "candidate.list", "candidate.open_target",
			"candidate.detail", "candidate.greet", "candidate.continue",
			"candidate.chat_modal", "candidate.chat_name", "candidate.chat_close",
			"candidate.followup_input", "candidate.contact_trigger",
			"candidate.contact_drawer", "candidate.contact_drawer_close",
			"candidate.contact_item", "position.open",
			"position.input", "position.item", "position.item_text", "position.panel",
		},
		"liepin": {
			"candidate.item", "candidate.list", "candidate.open_target",
			"candidate.detail", "candidate.greet", "candidate.continue",
			"candidate.chat_modal", "candidate.chat_name", "candidate.chat_close",
			"candidate.followup_input", "candidate.contact_trigger",
			"candidate.contact_drawer", "candidate.contact_drawer_close",
			"candidate.contact_item", "position.current",
			"position.open", "position.item", "position.item_text",
		},
		"hliepin": {
			"candidate.item", "candidate.list", "candidate.open_target",
			"candidate.detail", "candidate.greet", "candidate.greet_modal",
			"candidate.greet_job_open", "candidate.greet_job_item",
			"candidate.greet_job_list", "candidate.greet_job_content", "candidate.greet_job_name",
			"candidate.greet_job_click_title", "candidate.greet_job_selected_name", "candidate.greet_submit",
			"candidate.continue", "candidate.chat_modal", "candidate.chat_name",
			"candidate.chat_close", "candidate.contact_trigger",
			"candidate.contact_drawer", "candidate.contact_drawer_close",
			"candidate.contact_item", "candidate.page_number",
		},
	}
	for _, key := range []string{
		"candidate.request_phone",
		"candidate.request_wechat",
		"candidate.request_resume",
	} {
		selector, ok := cfg.Selectors[key]
		if !ok || len(selector.Target.Selectors) == 0 {
			t.Errorf("平台索要候选人信息能力缺少选择器：%s", key)
		}
	}
	for _, key := range required[platformID] {
		selector, ok := cfg.Selectors[key]
		if !ok || len(selector.Target.Selectors) == 0 {
			t.Errorf("旧版已使用的能力缺少选择器模板：%s", key)
		}
	}
}

// assertLegacyCandidateFields 验证旧版已经读取的候选人字段都保留在本地配置中。
func assertLegacyCandidateFields(t *testing.T, platformID string, cfg model.Config) {
	t.Helper()
	required := map[string][]string{
		"boss":    {"name", "basic_info", "education", "university", "description"},
		"zhaopin": {"name", "basic_info", "education", "description"},
		"liepin":  {"name", "basic_info", "education", "university", "description"},
		"hliepin": {"platform_candidate_id", "name", "basic_info", "education", "university", "description"},
	}
	for _, key := range required[platformID] {
		selector, ok := cfg.CandidateFields[key]
		if !ok || len(selector.Target.Selectors) == 0 {
			t.Errorf("旧版已读取的候选人字段缺少本地选择器：%s", key)
		}
	}
}

// assertConfigComments 验证平台 JSON 顶层、行为、动作和选择器都有中文说明。
func assertConfigComments(t *testing.T, content []byte) {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(content, &raw); err != nil {
		t.Fatalf("解析配置注释结构失败：%v", err)
	}
	for key, value := range raw {
		if strings.HasPrefix(key, "_") {
			continue
		}
		if _, ok := raw["_comment_"+key]; ok {
			continue
		}
		var object map[string]json.RawMessage
		if json.Unmarshal(value, &object) == nil && hasComment(object) {
			continue
		}
		t.Errorf("顶层属性 %s 缺少注释", key)
	}
	assertCommentedObject(t, raw["behavior"], "behavior")
	for _, key := range []string{"login_init_actions", "greeting_init_actions", "message_init_actions", "filter_actions"} {
		assertCommentedActions(t, raw[key], key)
	}
	for _, key := range []string{"selectors", "candidate_fields", "conversation_fields"} {
		assertCommentedSelectors(t, raw[key], key)
	}
}

// assertCommentedObject 验证普通 JSON 对象的每个业务属性都有同级注释。
func assertCommentedObject(t *testing.T, raw json.RawMessage, path string) {
	t.Helper()
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		t.Errorf("%s 不是对象", path)
		return
	}
	if !hasComment(object) {
		t.Errorf("%s 缺少对象作用说明", path)
	}
	for key := range object {
		if strings.HasPrefix(key, "_") {
			continue
		}
		if _, ok := object["_comment_"+key]; !ok {
			t.Errorf("%s.%s 缺少注释", path, key)
		}
	}
}

// assertCommentedActions 验证配置动作及其每个属性都有注释。
func assertCommentedActions(t *testing.T, raw json.RawMessage, path string) {
	t.Helper()
	var actions []map[string]json.RawMessage
	if json.Unmarshal(raw, &actions) != nil {
		t.Errorf("%s 不是动作数组", path)
		return
	}
	for index, action := range actions {
		actionPath := fmt.Sprintf("%s[%d]", path, index)
		if !hasComment(action) {
			t.Errorf("%s 缺少动作说明", actionPath)
		}
		for key := range action {
			if strings.HasPrefix(key, "_") {
				continue
			}
			if _, ok := action["_comment_"+key]; !ok {
				t.Errorf("%s.%s 缺少注释", actionPath, key)
			}
		}
	}
}

// assertCommentedSelectors 验证选择器集合中的对象、父级、目标和候选值都有说明。
func assertCommentedSelectors(t *testing.T, raw json.RawMessage, path string) {
	t.Helper()
	var selectors map[string]json.RawMessage
	if json.Unmarshal(raw, &selectors) != nil {
		t.Errorf("%s 不是选择器对象", path)
		return
	}
	for key, value := range selectors {
		assertCommentedSelectorSpec(t, value, path+"."+key)
	}
}

// assertCommentedSelectorSpec 按原规则检查单个旧对象，并对备用对象数组逐条检查完整说明。
func assertCommentedSelectorSpec(t *testing.T, raw json.RawMessage, path string) {
	t.Helper()
	if strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
		var variants []json.RawMessage
		if json.Unmarshal(raw, &variants) != nil || len(variants) == 0 {
			t.Errorf("%s 不是非空选择器数组", path)
			return
		}
		for index, variant := range variants {
			assertCommentedSelectorSpec(t, variant, fmt.Sprintf("%s[%d]", path, index))
		}
		return
	}
	var spec struct {
		Comment        string                     `json:"_comment"`
		Frames         []commentedSelectorGroup   `json:"frames"`
		FrameFallbacks [][]commentedSelectorGroup `json:"frame_fallbacks"`
		Parents        []commentedSelectorGroup   `json:"parents"`
		Target         commentedSelectorGroup     `json:"target"`
		Alternatives   []json.RawMessage          `json:"alternatives"`
	}
	if json.Unmarshal(raw, &spec) != nil {
		t.Errorf("%s 不是有效选择器", path)
		return
	}
	if strings.TrimSpace(spec.Comment) == "" {
		t.Errorf("%s 缺少选择器作用说明", path)
	}
	for index, group := range append(spec.Frames, spec.Parents...) {
		assertSelectorGroupComments(t, group, fmt.Sprintf("%s.parents[%d]", path, index))
	}
	for pathIndex, groups := range spec.FrameFallbacks {
		for index, group := range groups {
			assertSelectorGroupComments(t, group, fmt.Sprintf("%s.frame_fallbacks[%d][%d]", path, pathIndex, index))
		}
	}
	assertSelectorGroupComments(t, spec.Target, path+".target")
	for index, alternative := range spec.Alternatives {
		assertCommentedSelectorSpec(t, alternative, fmt.Sprintf("%s.alternatives[%d]", path, index))
	}
}

// commentedSelectorGroup 表示平台 JSON 中带说明的选择器组。
type commentedSelectorGroup struct {
	Comment   string                       `json:"_comment"`
	Selectors []commentedSelectorCandidate `json:"selectors"`
}

// commentedSelectorCandidate 表示平台 JSON 中带说明的候选选择器。
type commentedSelectorCandidate struct {
	Comment string `json:"_comment"`
}

// assertSelectorGroupComments 验证一层选择器组和全部候选值都有说明。
func assertSelectorGroupComments(t *testing.T, group commentedSelectorGroup, path string) {
	t.Helper()
	if strings.TrimSpace(group.Comment) == "" {
		t.Errorf("%s 缺少层级说明", path)
	}
	for index, candidate := range group.Selectors {
		if strings.TrimSpace(candidate.Comment) == "" {
			t.Errorf("%s.selectors[%d] 缺少候选选择器说明", path, index)
		}
	}
}

// hasComment 判断 JSON 对象是否包含非空 `_comment`。
func hasComment(object map[string]json.RawMessage) bool {
	var comment string
	return json.Unmarshal(object["_comment"], &comment) == nil && strings.TrimSpace(comment) != ""
}

// TestAllPlatformsSupportCandidateResume 验证BOSS按屏幕起跑，其余平台保留断点，前程无忧使用20人上限而不影响其他平台既有批量配置。
func TestAllPlatformsSupportCandidateResume(t *testing.T) {
	for _, id := range []string{"boss", "zhaopin", "51job", "liepin", "hliepin"} {
		runtime, err := RuntimeFor(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := runtime.(model.CandidateListResumer); ok != (id != "boss") {
			t.Fatalf("%s断点能力不符合平台启动方式", id)
		}
	}
	cfg, err := LoadConfig("51job")
	if err != nil || cfg.CandidateBatchSize != 5 || cfg.MaxItems != 100 {
		t.Fatalf("前程无忧小批上限错误：%d %v", cfg.CandidateBatchSize, err)
	}
}
