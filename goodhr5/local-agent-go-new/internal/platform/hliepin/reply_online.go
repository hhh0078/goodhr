// Package hliepin 从聊天框跳转的独立沟通页读取在线简历，核对原会话后恢复聊天，不操作附件。
package hliepin

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

var _ model.AutoReplyOnlineProfileReader = (*Runtime)(nil)

// onlineTabMatches 严格核对沟通页来源及唯一会话参数，不拼接网址访问候选人。
func onlineTabMatches(raw, target, thread string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || !threadPattern.MatchString(thread) {
		return false
	}
	query, err := url.ParseQuery(u.RawQuery)
	return err == nil && u.Scheme+"://"+u.Host+u.EscapedPath() == target && len(query["imId"]) == 1 && query.Get("imId") == thread
}

// waitOnlineTab 仅接管本次点击后追加的一个标签，其他页面增删或换序时不尝试关闭。
func waitOnlineTab(ctx context.Context, b model.Browser, before contract.PageListResult, target, thread string) (contract.PageInfo, error) {
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		pages, err := b.ListPages(wait)
		if err != nil {
			return contract.PageInfo{}, err
		}
		n := len(before.Pages)
		if len(pages.Pages) < n || len(pages.Pages) > n+1 {
			return contract.PageInfo{}, errors.New("打开在线简历时标签数量有变，请先核对页面")
		}
		for i, p := range before.Pages {
			if pages.Pages[i].URL != p.URL || pages.Pages[i].PageID != p.PageID {
				return contract.PageInfo{}, errors.New("打开在线简历时原标签已变化")
			}
		}
		if len(pages.Pages) == n+1 {
			p := pages.Pages[n]
			if p.PageID != "" && onlineTabMatches(p.URL, target, thread) {
				return p, nil
			}
		}
		select {
		case <-wait.Done():
			return contract.PageInfo{}, errors.New("未能确认本次打开的猎聘沟通页，已暂停这条回复")
		case <-time.After(120 * time.Millisecond):
		}
	}
}

// verifyOnlineTab 对照地址、选中行、聊天姓名及平台候选人编号，防止同名或切换会话时错存简历。
func verifyOnlineTab(ctx context.Context, b model.Browser, cfg model.Config, s model.AutoReplyConversationSnapshot, opened string) error {
	name, _, err := common.ReadOptional(ctx, b, cfg, "message.online_profile_name")
	if err != nil {
		return err
	}
	active, selected, err := common.ReadOptional(ctx, b, cfg, "message.online_profile_thread")
	if err != nil {
		return err
	}
	meta, _, err := common.ReadOptional(ctx, b, cfg, "message.online_profile_candidate")
	if err != nil {
		return err
	}
	// 左侧联系人按需渲染，老会话可能没有高亮行。新标签 imId、操作区 cid 和聊天姓名始终必须同时匹配。
	if selected {
		thread, err := parseHLiepinThreadID(active)
		if err != nil || thread != s.PlatformThreadID {
			return errors.New("沟通页选中的联系人已改变，未读取这份在线简历")
		}
	}
	if name != s.CandidateName || parseHLiepinAutoReplyCandidateID(meta) != s.PlatformCandidateID {
		return errors.New("沟通页候选人与原聊天未核对上，未使用这份在线简历")
	}
	page, err := common.UniqueCurrentPageURL(ctx, b)
	if err != nil || page != opened || !onlineTabMatches(page, cfg.Behavior.AutoReplyOnlineProfileURL, s.PlatformThreadID) {
		return errors.New("读取在线简历时沟通页已切换")
	}
	return nil
}

// closeOnlineTab 只关闭仍选中的本次沟通页，返回唯一原页并复核候选人和岗位。
func (r *Runtime) closeOnlineTab(ctx context.Context, b model.Browser, cfg model.Config, s model.AutoReplyConversationSnapshot, original string, tab contract.PageInfo) error {
	pages, err := b.ListPages(ctx)
	if err != nil {
		return err
	}
	current, err := common.UniqueCurrentPageURLFromList(pages)
	if err != nil || current != tab.URL || len(pages.Pages) == 0 || pages.Pages[len(pages.Pages)-1].PageID != tab.PageID || !pages.Pages[len(pages.Pages)-1].Current {
		return errors.New("沟通页位置已变，未关闭其他标签")
	}
	if err = b.ClosePage(ctx); err != nil {
		return err
	}
	pages, err = b.ListPages(ctx)
	if err != nil {
		return err
	}
	var found []contract.PageInfo
	for _, p := range pages.Pages {
		if p.URL == original {
			found = append(found, p)
		}
	}
	if len(found) != 1 {
		return errors.New("未能找到唯一的原聊天页")
	}
	if !found[0].Current {
		if _, err = b.UsePage(ctx, contract.PageUseRequest{PageID: found[0].PageID}); err != nil {
			return err
		}
	}
	return r.checkDelivery(ctx, b, cfg, s)
}

// ReadAutoReplyOnlineProfile 仅读取沟通页右侧真实渲染的简历，未展示正文时保留正常问答，不将在线资料冒充已收附件。
func (r *Runtime) ReadAutoReplyOnlineProfile(ctx context.Context, b model.Browser, cfg model.Config, s model.AutoReplyConversationSnapshot) (profile model.AutoReplyOnlineProfile, returnErr error) {
	target := cfg.Behavior.AutoReplyOnlineProfileURL
	if target == "" {
		return profile, model.ErrAutoReplyOnlineProfileUnavailable
	}
	if err := r.checkDelivery(ctx, b, cfg, s); err != nil {
		return profile, err
	}
	before, err := b.ListPages(ctx)
	if err != nil {
		return profile, err
	}
	original, err := common.UniqueCurrentPageURLFromList(before)
	if err != nil {
		return profile, err
	}
	for _, p := range before.Pages {
		if (!p.Current && p.URL == original) || onlineTabMatches(p.URL, target, s.PlatformThreadID) {
			return profile, errors.New("已有同一聊天或沟通页，请先收起重复标签")
		}
	}
	if err = common.ClickRequired(ctx, b, cfg, "message.online_profile_entry"); err != nil {
		if common.IsElementMissing(err) {
			return profile, model.ErrAutoReplyOnlineProfileUnavailable
		}
		return profile, err
	}
	tab, err := waitOnlineTab(ctx, b, before, target, s.PlatformThreadID)
	if err != nil {
		return profile, err
	}
	if _, err = b.UsePage(ctx, contract.PageUseRequest{PageID: tab.PageID}); err != nil {
		return profile, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		defer cancel()
		if closeErr := r.closeOnlineTab(cleanup, b, cfg, s, original, tab); closeErr != nil {
			profile = model.AutoReplyOnlineProfile{}
			returnErr = closeErr
		}
	}()
	if err = verifyOnlineTab(ctx, b, cfg, s, tab.URL); err != nil {
		return profile, err
	}
	header, _, err := common.ReadOptional(ctx, b, cfg, "message.online_profile_header")
	if err != nil {
		return profile, err
	}
	body, _, err := common.ReadOptional(ctx, b, cfg, "message.online_profile_body")
	if err != nil {
		return profile, err
	}
	if err = verifyOnlineTab(ctx, b, cfg, s, tab.URL); err != nil {
		return profile, err
	}
	if strings.TrimSpace(body) == "" {
		return profile, model.ErrAutoReplyOnlineProfileUnavailable
	}
	profile = common.ParseAutoReplyOnlineProfileText(strings.Join([]string{s.CandidateName, header, body}, "\n"), s.CandidateName)
	profile.Mode = model.DetailRecognitionMode(cfg.ID)
	profile.SourceKey = "online:" + common.HashText(profile.CandidateName+"|"+profile.RawText)
	return profile, nil
}
