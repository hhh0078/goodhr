// Package boss 根据 BOSS 消息入口的未读总数巡查虚拟联系人列表，通过真实滚轮加载更早的会话。
package boss

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

// inboxScan 保存本次运行的巡查方向与最近交给服务器的未读集合，不保存消息或发送状态。
type inboxScan struct {
	direction  int
	stationary int
	offered    string
	remaining  *int
}

// AutoReplyInboxUnread 返回最近一次真实读取的消息入口角标，供云端区分等待新来信与继续翻页。
func (r *Runtime) AutoReplyInboxUnread() *int {
	return r.inboxScan.remaining
}

// scanBossInbox 优先处理当前未读，未读未减少时向下寻找下一批，到底后重新从上方查找。
func (r *Runtime) scanBossInbox(ctx context.Context, browser model.Browser, cfg model.Config) ([]model.Conversation, error) {
	r.inboxScan.remaining = nil
	rows, err := r.readBossContacts(ctx, browser, cfg)
	if err != nil {
		return nil, err
	}
	if _, ok := cfg.Selectors["message.entry_unread_count"]; !ok {
		return rows, nil
	}
	text, found, err := common.ReadOptional(ctx, browser, cfg, "message.entry_unread_count")
	if err != nil {
		return nil, err
	}
	total := 0
	if found && text != "" {
		total, err = strconv.Atoi(strings.TrimSuffix(text, "+"))
		if err != nil || total < 0 {
			return nil, fmt.Errorf("BOSS 消息入口的未读数暂时读不清，请稍后再试")
		}
	}
	scan := &r.inboxScan
	scan.remaining = &total
	if total == 0 && scan.direction == 0 {
		scan.offered = ""
		return rows, nil
	}
	if total == 0 {
		scan.direction = -1
	}
	// 每条设备命令最多翻三屏；服务器可在两轮之间处理停止和新待办。
	for turn := 0; ; turn++ {
		unread := make([]model.Conversation, 0)
		var keys []string
		for _, row := range rows {
			if row.Unread {
				unread = append(unread, row)
				keys = append(keys, row.PlatformThreadID+"="+row.Fields["unread_count"])
			}
		}
		sig := strings.Join(keys, "\n")
		if sig != "" && (sig != scan.offered || turn == 3) {
			scan.offered = sig
			if scan.direction != 0 {
				return unread, nil
			}
			return rows, nil
		}
		if len(rows) == 0 || turn == 3 {
			return unread, nil
		}
		if scan.direction == 0 {
			scan.direction = 1
		}
		anchor, err := common.RequiredSelector(cfg, "message.drawer_scroll")
		if err != nil {
			return nil, err
		}
		tail, err := common.IndexedSelector(cfg, "message.contact_item", rows[len(rows)-1].Index)
		if err != nil {
			return nil, err
		}
		distance := max(320, min(1200, 2*cfg.ScrollDistance)) * scan.direction
		moved, err := browser.Scroll(ctx, contract.ScrollRequest{WheelAnchor: &anchor, ProgressTarget: &tail, Distance: distance, MaxAttempts: 1, WaitMS: 450})
		if err != nil {
			return nil, err
		}
		next, err := r.readBossContacts(ctx, browser, cfg)
		if err != nil {
			return nil, err
		}
		if len(next) == 0 {
			return nil, nil
		}
		same := slices.EqualFunc(rows, next, func(a, b model.Conversation) bool { return a.PlatformThreadID == b.PlatformThreadID })
		if same && moved.ProgressTargetMoved == nil {
			return nil, fmt.Errorf("BOSS 联系人列表没有返回滚动位置，稍后继续查找未读")
		}
		if same && !*moved.ProgressTargetMoved {
			scan.stationary++
		} else {
			scan.stationary = 0
		}
		log.Printf("event=boss_unread_scroll total_unread=%d rendered_rows=%d unread_rows=%d direction=%d window_changed=%t stationary=%d", total, len(next), len(unread), scan.direction, !same, scan.stationary)
		rows = next
		if scan.stationary >= 2 {
			scan.stationary = 0
			if scan.direction < 0 {
				scan.direction = 0
				scan.offered = ""
				return rows, nil
			}
			scan.direction = -1
		}
	}
}

// seekBossContact 用真实滚轮找回已卸载的原生行。到边界时只反向一次，不点击、不靠行号猜人。
func seekBossContact(ctx context.Context, browser model.Browser, cfg model.Config, request contract.ElementFindAllRequest, searchOlder bool) ([]contract.FindAllItem, error) {
	anchor, err := common.RequiredSelector(cfg, "message.drawer_scroll")
	if err != nil {
		return nil, err
	}
	first, err := common.IndexedSelector(cfg, "message.contact_item", 0)
	if err != nil {
		return nil, err
	}
	// 虚拟列表翻页后行坐标可能不变，同时比对首行编号，避免把替换内容误认为到顶。
	head := contract.ElementFindAllRequest{Selector: first, MaxItems: 1, ExpectedMissing: true}
	if field, ok := cfg.ConversationFields["thread_id"]; ok {
		head.Fields = map[string]contract.SelectorSpec{"id": field}
	}
	previous, err := browser.FindAll(ctx, head)
	if err != nil {
		return nil, err
	}
	direction, stationary := -1, 0
	// 行锚点只用来核对进度，定位不到目标时不在每一屏都等待完整的列表加载超时。
	request.Selector = request.Selector.MapVariants(func(spec contract.SelectorSpec) contract.SelectorSpec {
		spec.TimeoutMS = 350
		return spec
	})
	for turn := 0; turn < 24; turn++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		moved, err := browser.Scroll(ctx, contract.ScrollRequest{WheelAnchor: &anchor, ProgressTarget: &first, Distance: direction * 2400, MaxAttempts: 1, WaitMS: 420})
		if err != nil {
			return nil, err
		}
		rows, err := browser.FindAll(ctx, request)
		if err != nil || len(rows) > 0 {
			return rows, err
		}
		next, err := browser.FindAll(ctx, head)
		if err != nil {
			return nil, err
		}
		changed := !slices.EqualFunc(previous, next, func(a, b contract.FindAllItem) bool { return a.Fields["id"] == b.Fields["id"] && a.Text == b.Text })
		previous = next
		if changed || moved.ProgressTargetMoved == nil || *moved.ProgressTargetMoved {
			stationary = 0
			continue
		}
		stationary++
		if stationary == 2 {
			if !searchOlder || direction > 0 {
				break
			}
			direction, stationary = 1, 0
		}
	}
	return nil, nil
}

// restoreFollowupRow 只有已送达后确需继续操作，才向顶部寻找活动行，发送前仍必须通过原有完整核验。
func (r *Runtime) restoreFollowupRow(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot) error {
	bound, ok := r.readbackSnapshot(snapshot)
	if !ok {
		return nil
	}
	if err := verifyBossReadback(ctx, browser, cfg, bound); err != nil {
		return err
	}
	active, err := common.RequiredSelector(cfg, "message.current_thread_id")
	if err != nil {
		return err
	}
	request := contract.ElementFindAllRequest{Selector: active, MaxItems: 2, ExpectedMissing: true}
	rows, err := browser.FindAll(ctx, request)
	if err == nil && len(rows) == 0 {
		rows, err = seekBossContact(ctx, browser, cfg, request, false)
	}
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return fmt.Errorf("BOSS 回复已送达，但未找回唯一活动会话，本次没有继续操作")
	}
	return verifyBossOpenAction(ctx, browser, cfg, snapshot, bound.DeliveryPageURL)
}
