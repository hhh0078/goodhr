// 本文件用合成的猎聘聊天与沟通页验证跨标签核身、在线简历采集及原聊天恢复。
package hliepin

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

type hunterOnlineBrowser struct {
	*replyBrowser
	rowMode                                       string
	opened, selected, swapped, empty, wrongOrigin bool
	closedCount                                   int
}

// ListPages 模拟点击后新开标签但 Worker 仍以原页为当前页。
func (b *hunterOnlineBrowser) ListPages(context.Context) (contract.PageListResult, error) {
	pages := []contract.PageInfo{{Current: !b.selected, PageID: "0", URL: b.page}}
	if b.opened {
		pages = append(pages, contract.PageInfo{Current: b.selected, PageID: "1", URL: b.cfg.Behavior.AutoReplyOnlineProfileURL + "?imId=" + b.id})
	}
	return contract.PageListResult{Pages: pages}, nil
}

// Click 只允许按本平台选择器打开沟通页，不得索要或点击附件。
func (b *hunterOnlineBrowser) Click(_ context.Context, q contract.ElementClickRequest) (contract.ClickResult, error) {
	if q.Selector.Description != b.cfg.Selectors["message.online_profile_entry"].Description || b.opened {
		return contract.ClickResult{}, errors.New("发生额外点击")
	}
	b.opened = true
	return contract.ClickResult{Clicked: true}, nil
}

// UsePage 只允许切换到新增的沟通页。
func (b *hunterOnlineBrowser) UsePage(_ context.Context, q contract.PageUseRequest) (contract.PageInfo, error) {
	if q.PageID != "1" || !b.opened {
		return contract.PageInfo{}, errors.New("选择了无关标签")
	}
	b.selected = true
	return contract.PageInfo{}, nil
}

// ClosePage 验证关闭的是本轮新页，并可模拟切回后原候选人已改变。
func (b *hunterOnlineBrowser) ClosePage(context.Context) error {
	if !b.selected {
		return errors.New("关闭了原页面")
	}
	b.opened, b.selected = false, false
	b.closedCount++
	if b.wrongOrigin {
		b.cid = "changed"
	}
	return nil
}

// Read 返回沟通页可见资料，在正文读取后模拟同名候选人切换。
func (b *hunterOnlineBrowser) Read(ctx context.Context, q contract.ElementReadRequest) (contract.ReadResult, error) {
	if !b.selected {
		return b.replyBrowser.Read(ctx, q)
	}
	cid := b.cid
	if b.interrupt {
		cid = "other"
	}
	fields := map[string]string{"name": "同名", "thread": url.QueryEscape(fmt.Sprintf(`{"to_imid":"%s"}`, b.id)), "candidate": "cid=" + cid, "header": "本科 27岁", "body": "工作经历\n2020.02 - 至今\n前端研发"}
	for key, value := range fields {
		if q.Selector.Description == b.cfg.Selectors["message.online_profile_"+key].Description {
			if key == "thread" {
				switch b.rowMode {
				case "noRow":
					return contract.ReadResult{}, &contract.WorkerError{Body: contract.WorkerErrorBody{Code: "ELEMENT_NOT_FOUND"}}
				case "wrongRow":
					value = url.QueryEscape(`{"to_imid":"another-thread"}`)
				}
			}
			if key == "body" {
				b.interrupt = b.swapped
				if b.empty {
					value = ""
				}
			}
			return contract.ReadResult{Value: value}, nil
		}
	}
	return contract.ReadResult{}, errors.New("未知字段")
}

// TestHunterOnlineIdentity 验证真实配置、候选人切换、空简历和恢复失败均不会误存资料。
func TestHunterOnlineIdentity(t *testing.T) {
	for _, mode := range []string{"normal", "noRow", "wrongRow", "changed", "empty", "wrongOrigin", "existing"} {
		t.Run(mode, func(t *testing.T) {
			browser, s := newReplyBrowser(t, 2)
			b := &hunterOnlineBrowser{replyBrowser: browser, rowMode: mode, swapped: mode == "changed", empty: mode == "empty", wrongOrigin: mode == "wrongOrigin", opened: mode == "existing"}
			got, err := NewRuntime().ReadAutoReplyOnlineProfile(context.Background(), b, b.cfg, s)
			if mode == "normal" || mode == "noRow" {
				if err != nil || got.Mode != "dom" || !strings.Contains(got.RawText, "前端研发") || got.CandidateName != s.CandidateName || got.SourceKey == "" || got.EducationLevel != "本科" {
					t.Fatalf("未读取有效资料 %+v %v", got, err)
				}
			} else if err == nil || got.RawText != "" || got.SourceKey != "" || errors.Is(err, model.ErrAutoReplyOnlineProfileUnavailable) != (mode == "empty") {
				t.Fatalf("未能安全拒绝 %+v %v", got, err)
			}
			if mode == "existing" {
				if b.closedCount != 0 {
					t.Fatal("关闭了已有标签")
				}
			} else if b.closedCount != 1 || b.opened {
				t.Fatal("未恢复原聊天")
			}
		})
	}
}

// TestHunterOnlineURL 验证来源、路径和会话编号任何一项错误都不能接管该页面。
func TestHunterOnlineURL(t *testing.T) {
	target := pagingConfig(t).Behavior.AutoReplyOnlineProfileURL
	id := strings.Repeat("b", 32)
	for _, bad := range []string{target + "?imId=" + id + "&imId=" + id, target + "?imId=" + id + "#changed", target + "/x?imId=" + id, "https://other.invalid/im/showmsgnewpage?imId=" + id, target + "?imId=wrong"} {
		if onlineTabMatches(bad, target, id) {
			t.Fatal("错误网址通过核验")
		}
	}
}
