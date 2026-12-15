// Package liepin 文件作用：实现猎聘企业端自动回复中的简历索要、在线简历读取和附件下载。
package liepin

import (
	"context"
	"fmt"
	"goodhr5/local-agent-go-new/internal/platform/liepinim"
	"regexp"
	"strings"
	"time"

	"goodhr5/local-agent-go-new/internal/browser/contract"
	"goodhr5/local-agent-go-new/internal/platform/common"
	"goodhr5/local-agent-go-new/internal/platform/model"
)

var liepinEmailPattern = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}`)
var liepinPhoneLabelPattern = regexp.MustCompile(`(?i)(?:手机|电话|联系方式|mobile|phone)\s*[:：]?\s*([+＋]?[0-9][0-9 ()\-]{5,24}[0-9])`)
var liepinWechatPattern = regexp.MustCompile(`(?i)(?:微信|wechat)\s*[:：]?\s*([a-z0-9_\-]{5,32})`)
var liepinAgePattern = regexp.MustCompile(`([1-9][0-9]?)\s*岁`)

// RequestAutoReplyResume 在当前已核对的候选人聊天框中索要简历。
func (r *Runtime) RequestAutoReplyResume(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot) error {
	if _, _, err := waitLiepinConversation(ctx, browser, cfg, snapshot.CandidateName, snapshot.CommunicationPosition); err != nil {
		return err
	}
	available, err := common.ProbeSelectorExists(ctx, browser, cfg, "candidate.request_resume")
	if err != nil {
		return err
	}
	if !available {
		return model.ErrAutoReplyResumeRequestUnavailable
	}
	return common.RequestCandidateInfo(ctx, browser, cfg, model.CandidateInfoRequest{RequestResume: true})
}

// CollectAutoReplyResume 优先返回已核实落盘的真实附件，由公共流程解析正文和联系方式。
// 在线简历是补充来源，不能在附件下载成功后再占用采集预算、导致整个结果丢失。
func (r *Runtime) CollectAutoReplyResume(ctx context.Context, browser model.Browser, cfg model.Config, snapshot model.AutoReplyConversationSnapshot) (model.AutoReplyResumeBundle, error) {
	if !snapshot.ResumeCardAvailable {
		return model.AutoReplyResumeBundle{}, fmt.Errorf("%s当前会话没有候选人简历卡片", cfg.Name)
	}
	if _, _, err := waitLiepinConversation(ctx, browser, cfg, snapshot.CandidateName, snapshot.CommunicationPosition); err != nil {
		return model.AutoReplyResumeBundle{}, err
	}
	if cfg.Behavior.AutoReplyResumeLoadsHistory {
		pinned, confirmed, err := liepinRecentResumeSource(ctx, browser, cfg, snapshot)
		if err != nil {
			return model.AutoReplyResumeBundle{}, err
		}
		if confirmed {
			cfg = pinned
		} else if snapshot.HistoryAfter != nil {
			h, err := readLiepinHistoryWindow(ctx, browser, cfg, nil, 5000, snapshot.HistoryAfter)
			if err != nil {
				return model.AutoReplyResumeBundle{}, err
			}
			if !h.ResumeCardAvailable || snapshot.ResumeSourceMessageID == "" || h.ResumeSourceMessageID != snapshot.ResumeSourceMessageID {
				return model.AutoReplyResumeBundle{}, fmt.Errorf("没找到本次重新联系后发来的那份附件，暂不下载")
			}
		} else if err := prepareLiepinResumeSource(ctx, browser, cfg, snapshot.ResumeSourceMessageID); err != nil {
			return model.AutoReplyResumeBundle{}, err
		}
		if err := r.VerifyAutoReplyConversationIdentity(ctx, browser, cfg, snapshot); err != nil {
			return model.AutoReplyResumeBundle{}, err
		}
	}
	attachmentText, attachmentPaths, err := liepinim.CollectAttachment(ctx, browser, cfg, func(check context.Context) error {
		return r.VerifyAutoReplyConversationIdentity(check, browser, cfg, snapshot)
	})
	if err != nil {
		return model.AutoReplyResumeBundle{}, err
	}
	if err = ctx.Err(); err != nil {
		return model.AutoReplyResumeBundle{}, err
	}
	if err = ensureLiepinAutoReplyConversation(ctx, browser, cfg, snapshot); err != nil {
		return model.AutoReplyResumeBundle{}, fmt.Errorf("恢复%s候选人聊天框失败：%w", cfg.Name, err)
	}
	if err = ctx.Err(); err != nil {
		return model.AutoReplyResumeBundle{}, err
	}
	resumeText := joinLiepinResumeText("", attachmentText)
	phone, email, wechat := parseLiepinContacts(resumeText)
	birthYM, precision := parseLiepinBirthYM(resumeText, time.Now())
	return model.AutoReplyResumeBundle{
		CandidateName: snapshot.CandidateName, Gender: snapshot.Gender,
		Phone: phone, Email: email, Wechat: wechat, BirthYM: birthYM,
		BirthYMPrecision: precision, OnlineResumeText: resumeText,
		AttachmentPaths: attachmentPaths, ResumeSourceMessageID: snapshot.ResumeSourceMessageID,
	}, nil
}

// collectLiepinOnlineResume 打开候选人在线简历浮层，读取正文后确认关闭浮层。
func collectLiepinOnlineResume(ctx context.Context, browser model.Browser, cfg model.Config) (text string, returnErr error) {
	selector, err := common.RequiredSelector(cfg, "message.resume_online_entry")
	if err != nil {
		return "", err
	}
	_, err = browser.Click(ctx, contract.ElementClickRequest{Selector: selector, ViewportMargin: 0})
	if err != nil {
		return "", fmt.Errorf("打开%s在线简历失败：%w", cfg.Name, err)
	}
	defer func() {
		if closeErr := common.CloseCandidateDetail(context.WithoutCancel(ctx), browser, cfg); closeErr != nil && returnErr == nil {
			returnErr = fmt.Errorf("关闭%s在线简历失败：%w", cfg.Name, closeErr)
		}
	}()
	detail, err := common.ExtractCandidateDetail(ctx, browser, cfg)
	if err != nil {
		return "", fmt.Errorf("读取%s在线简历失败：%w", cfg.Name, err)
	}
	if strings.TrimSpace(detail.Text) == "" {
		return "", fmt.Errorf("%s在线简历正文是空的", cfg.Name)
	}
	return strings.TrimSpace(detail.Text), nil
}

// joinLiepinResumeText 合并在线简历和附件文本，并保留来源标题。
func joinLiepinResumeText(onlineText string, attachmentText string) string {
	parts := make([]string, 0, 2)
	if onlineText = strings.TrimSpace(onlineText); onlineText != "" {
		parts = append(parts, "在线简历\n"+onlineText)
	}
	if attachmentText = strings.TrimSpace(attachmentText); attachmentText != "" {
		parts = append(parts, "附件简历\n"+attachmentText)
	}
	return strings.Join(parts, "\n\n")
}

// parseLiepinContacts 从简历正文提取有明确标签的手机号、邮箱和微信。
func parseLiepinContacts(value string) (string, string, string) {
	phone := ""
	if match := liepinPhoneLabelPattern.FindStringSubmatch(value); len(match) == 2 {
		phone = normalizeLiepinPhone(match[1])
	}
	email := strings.ToLower(liepinEmailPattern.FindString(value))
	wechat := ""
	if match := liepinWechatPattern.FindStringSubmatch(value); len(match) == 2 {
		wechat = strings.TrimSpace(match[1])
	}
	return phone, email, wechat
}

// normalizeLiepinPhone 保留可选国际区号并删除空格、括号和横线。
func normalizeLiepinPhone(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "＋", "+"))
	prefix := ""
	if strings.HasPrefix(value, "+") {
		prefix = "+"
	}
	var digits strings.Builder
	for _, char := range value {
		if char >= '0' && char <= '9' {
			digits.WriteRune(char)
		}
	}
	if digits.Len() < 6 || digits.Len() > 20 {
		return ""
	}
	return prefix + digits.String()
}

// parseLiepinBirthYM 按页面年龄估算出生年份，月份未知时只保存年份精度。
func parseLiepinBirthYM(value string, now time.Time) (string, string) {
	match := liepinAgePattern.FindStringSubmatch(value)
	if len(match) != 2 {
		return "", ""
	}
	age := 0
	for _, char := range match[1] {
		age = age*10 + int(char-'0')
	}
	if age < 16 || age > 80 {
		return "", ""
	}
	return fmt.Sprintf("%04d", now.Year()-age), "year_estimated"
}
