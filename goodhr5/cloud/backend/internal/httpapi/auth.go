// 本文件负责用户注册、登录、身份校验和登录用户信息。
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const codeTTL = 5 * time.Minute
const maxLoginCodeAttempts = 3
const sessionTTL = 30 * 24 * time.Hour
const passwordFailureTTL = 15 * time.Minute
const maxPasswordLoginAttempts = 5
const chinaTimezoneName = "Asia/Shanghai"

type AuthService struct {
	store                       AuthStore
	passwords                   PasswordStore
	mailer                      Mailer
	exposeDebugCode             bool
	tenantStore                 TenantStore
	invitations                 InvitationStore
	subscriptions               SubscriptionStore
	systemConfigs               SystemConfigStore
	userActivity                UserActivityStore
	aiWallet                    *AIWalletService
	wechatFollowStore           WechatFollowStore
	superAdmins                 map[string]struct{}
	universalLoginCodeOffsetMin int
}

type sendCodeRequest struct {
	Email string `json:"email"`
}

type loginRequest struct {
	Email             string `json:"email"`
	Code              string `json:"code"`
	Password          string `json:"password"`
	InviterID         string `json:"inviter_id"`
	AgreementAccepted bool   `json:"agreement_accepted"`
	RegisterOnly      bool   `json:"register_only"`
}

type passwordLoginRequest struct {
	Email             string `json:"email"`
	Password          string `json:"password"`
	AgreementAccepted bool   `json:"agreement_accepted"`
}

type setupPasswordRequest struct {
	Password string `json:"password"`
}

// NewAuthService 创建用户认证服务，并注入邮件、租户、会员和系统配置依赖。
func NewAuthService(store AuthStore, passwords PasswordStore, mailer Mailer, exposeDebugCode bool, tenantStore TenantStore, invitations InvitationStore, subscriptions SubscriptionStore, systemConfigs SystemConfigStore, userActivity UserActivityStore, aiWallet *AIWalletService, superAdmins []string, universalLoginCodeOffsetMin int) *AuthService {
	superAdminMap := make(map[string]struct{}, len(superAdmins))
	for _, email := range superAdmins {
		normalized, ok := normalizeEmail(email)
		if !ok {
			continue
		}
		superAdminMap[normalized] = struct{}{}
	}
	return &AuthService{
		store:                       store,
		passwords:                   passwords,
		mailer:                      mailer,
		exposeDebugCode:             exposeDebugCode,
		tenantStore:                 tenantStore,
		invitations:                 invitations,
		subscriptions:               subscriptions,
		systemConfigs:               systemConfigs,
		userActivity:                userActivity,
		aiWallet:                    aiWallet,
		superAdmins:                 superAdminMap,
		universalLoginCodeOffsetMin: universalLoginCodeOffsetMin,
	}
}

func (s *AuthService) SendCode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req sendCodeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	email, ok := normalizeEmail(req.Email)
	if !ok || isWechatAccount(email) {
		writeError(w, http.StatusBadRequest, "invalid email")
		return
	}
	if !s.emailDomainAllowed(email) {
		writeError(w, http.StatusForbidden, "该邮箱域名不在白名单内，请使用qq邮箱、163 等等常见邮箱域名")
		return
	}

	code, err := randomDigits(4)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate code")
		return
	}

	if err := s.store.SaveLoginCode(email, code, codeTTL); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save code")
		return
	}
	accountExists, passwordSet, err := s.passwords.AccountStatus(email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取账号状态失败")
		return
	}

	log.Printf("GoodHR 登录验证码已生成 email=%s code_length=%d", email, len(code))
	if err := s.mailer.SendLoginCode(email, code); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to send code")
		return
	}

	response := map[string]any{
		"ok":             true,
		"email":          email,
		"expires_in":     int(codeTTL.Seconds()),
		"is_new_account": !accountExists,
		"password_set":   passwordSet,
	}
	if s.exposeDebugCode {
		response["debug_code"] = code
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *AuthService) Login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	email, ok := normalizeEmail(req.Email)
	if !ok || isWechatAccount(email) {
		writeError(w, http.StatusBadRequest, "invalid email")
		return
	}
	accountExists, passwordSet, err := s.passwords.AccountStatus(email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取账号状态失败")
		return
	}
	if req.RegisterOnly && accountExists {
		writeError(w, http.StatusConflict, "这个邮箱已经有账号了，请选择“已有账号”登录。")
		return
	}

	code := strings.TrimSpace(req.Code)
	if !accountExists && !req.AgreementAccepted {
		writeError(w, http.StatusForbidden, "请先阅读并同意 GoodHR 使用协议")
		return
	}
	if accountExists && s.userActivity != nil {
		accepted, err := s.userActivity.HasAcceptedAgreement(email)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed read agreement status")
			return
		}
		if !accepted && !req.AgreementAccepted {
			writeError(w, http.StatusForbidden, "请先阅读并同意 GoodHR 使用协议")
			return
		}
	}
	if !accountExists {
		if !s.emailDomainAllowed(email) {
			writeError(w, http.StatusForbidden, "该邮箱域名不在白名单内，请使用qq邮箱、163 等等常见邮箱域名")
			return
		}
		if err := validateNewPassword(req.Password); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	matched, err := s.loginCodeMatched(email, code, time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify code")
		return
	}
	if !matched {
		status := http.StatusUnauthorized
		if len(code) != 4 {
			status = http.StatusBadRequest
		}
		writeError(w, status, "验证码错误")
		return
	}
	if !accountExists {
		passwordHash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "密码保存失败，请稍后再试")
			return
		}
		if req.RegisterOnly {
			// 注册必须原子创建，不能给并发出现的老账号补设或覆盖密码。
			err = s.passwords.CreateAccount(email, string(passwordHash))
		} else {
			err = s.passwords.SavePasswordHash(email, string(passwordHash))
		}
		if err != nil {
			if errors.Is(err, ErrPasswordAlreadySet) || errors.Is(err, ErrAccountAlreadyExists) {
				writeError(w, http.StatusConflict, "这个邮箱已经有账号了，请选择“已有账号”登录。")
				return
			}
			writeError(w, http.StatusInternalServerError, "密码保存失败，请稍后再试")
			return
		}
		passwordSet = true
	}

	s.completeLogin(w, email, strings.TrimSpace(req.InviterID), req.AgreementAccepted, !passwordSet, "email")
}

// PasswordLogin 使用邮箱和密码创建登录会话。
func (s *AuthService) PasswordLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req passwordLoginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	email, ok := normalizeEmail(req.Email)
	if !ok || isWechatAccount(email) || req.Password == "" {
		writeError(w, http.StatusBadRequest, "请输入邮箱和密码")
		return
	}
	allowed, err := s.store.PasswordLoginAllowed(email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "暂时没查到登录状态，请稍后再试")
		return
	}
	if !allowed {
		writeError(w, http.StatusTooManyRequests, "密码连续输错了几次，先等 15 分钟，或者用验证码登录")
		return
	}
	accountExists, passwordSet, err := s.passwords.AccountStatus(email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取账号状态失败")
		return
	}
	if accountExists && !passwordSet {
		writeError(w, http.StatusForbidden, "这个老账号还没有密码，请先用验证码登录并设置密码")
		return
	}
	passwordHash, err := s.passwords.PasswordHash(email)
	if err != nil && !errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusInternalServerError, "读取账号状态失败")
		return
	}
	if !accountExists || err != nil || bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(req.Password)) != nil {
		if err := s.store.RecordPasswordLoginFailure(email); err != nil {
			writeError(w, http.StatusInternalServerError, "暂时没记住登录状态，请稍后再试")
			return
		}
		writeError(w, http.StatusUnauthorized, "邮箱或密码不正确")
		return
	}
	if err := s.store.ClearPasswordLoginFailures(email); err != nil {
		writeError(w, http.StatusInternalServerError, "暂时没记住登录状态，请稍后再试")
		return
	}
	if s.userActivity != nil {
		accepted, err := s.userActivity.HasAcceptedAgreement(email)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed read agreement status")
			return
		}
		if !accepted && !req.AgreementAccepted {
			writeError(w, http.StatusForbidden, "请先阅读并同意 GoodHR 使用协议")
			return
		}
	}
	s.completeLogin(w, email, "", req.AgreementAccepted, false, "password")
}

// SetupPassword 为验证码登录后的历史账号补设密码。
func (s *AuthService) SetupPassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	session, err := s.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}
	var req setupPasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if err := validateNewPassword(req.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	_, passwordSet, err := s.passwords.AccountStatus(session.Email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取账号状态失败")
		return
	}
	if passwordSet {
		writeError(w, http.StatusConflict, "密码已经设置过了，想换的话去「个人配置 - 账号安全」里修改")
		return
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密码保存失败，请稍后再试")
		return
	}
	if err := s.passwords.SavePasswordHash(session.Email, string(passwordHash)); err != nil {
		if errors.Is(err, ErrPasswordAlreadySet) {
			writeError(w, http.StatusConflict, "密码已经设置过了，想换的话去「个人配置 - 账号安全」里修改")
			return
		}
		writeError(w, http.StatusInternalServerError, "密码保存失败，请稍后再试")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "password_set": true})
}

// changePasswordRequest 是修改密码接口的请求体。
type changePasswordRequest struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

// ChangePassword 在登录态下校验旧密码并更换新密码。
func (s *AuthService) ChangePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	session, err := s.SessionFromRequest(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}
	var req changePasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	currentHash, err := s.passwords.PasswordHash(session.Email)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusConflict, "这个账号还没设置过密码，请先用验证码登录后设置")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取账号密码失败")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(currentHash), []byte(req.OldPassword)) != nil {
		writeError(w, http.StatusUnauthorized, "旧密码不对，再想想看")
		return
	}
	if strings.TrimSpace(req.NewPassword) == strings.TrimSpace(req.OldPassword) {
		writeError(w, http.StatusBadRequest, "新密码别和旧密码一样，换个新的吧")
		return
	}
	if err := validateNewPassword(req.NewPassword); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密码保存失败，请稍后再试")
		return
	}
	if err := s.passwords.UpdatePasswordHash(session.Email, string(passwordHash)); err != nil {
		writeError(w, http.StatusInternalServerError, "密码保存失败，请稍后再试")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// sendPasswordResetCodeRequest 是发送重置密码验证码接口的请求体。
type sendPasswordResetCodeRequest struct {
	Email string `json:"email"`
}

// SendPasswordResetCode 给已经设置过密码的账号发送重置密码验证码。
func (s *AuthService) SendPasswordResetCode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req sendPasswordResetCodeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	email, ok := normalizeEmail(req.Email)
	if !ok || isWechatAccount(email) {
		writeError(w, http.StatusBadRequest, "invalid email")
		return
	}
	exists, passwordSet, err := s.passwords.AccountStatus(email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取账号状态失败")
		return
	}
	// 账号不存在或还没设过密码时同样按成功返回，避免别人借此试探哪些邮箱注册过。
	if !exists || !passwordSet {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "expires_in": int(codeTTL.Seconds())})
		return
	}
	code, err := randomDigits(4)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate code")
		return
	}
	if err := s.store.SavePasswordResetCode(email, code, codeTTL); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save code")
		return
	}
	log.Printf("GoodHR 重置密码验证码已生成 email=%s code_length=%d", email, len(code))
	if err := s.mailer.SendPasswordResetCode(email, code); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to send code")
		return
	}
	response := map[string]any{"ok": true, "expires_in": int(codeTTL.Seconds())}
	if s.exposeDebugCode {
		response["debug_code"] = code
	}
	writeJSON(w, http.StatusOK, response)
}

// resetPasswordRequest 是重置密码接口的请求体。
type resetPasswordRequest struct {
	Email    string `json:"email"`
	Code     string `json:"code"`
	Password string `json:"password"`
}

// ResetPassword 用邮箱验证码为账号重设密码。
func (s *AuthService) ResetPassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req resetPasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	email, ok := normalizeEmail(req.Email)
	if !ok || isWechatAccount(email) {
		writeError(w, http.StatusBadRequest, "invalid email")
		return
	}
	code := strings.TrimSpace(req.Code)
	if len(code) != 4 {
		writeError(w, http.StatusBadRequest, "验证码错误")
		return
	}
	if err := validateNewPassword(req.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	matched, err := s.store.ConsumePasswordResetCode(email, code)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify code")
		return
	}
	if !matched {
		writeError(w, http.StatusUnauthorized, "验证码错误")
		return
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密码保存失败，请稍后再试")
		return
	}
	if err := s.passwords.UpdatePasswordHash(email, string(passwordHash)); err != nil {
		writeError(w, http.StatusInternalServerError, "密码保存失败，请稍后再试")
		return
	}
	if err := s.store.ClearPasswordLoginFailures(email); err != nil {
		log.Printf("GoodHR 重置密码后清理登录失败计数失败 email=%s err=%v", email, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// completeLogin 保存会话并完成登录后的账号初始化。
func (s *AuthService) completeLogin(w http.ResponseWriter, email string, inviterID string, agreementAccepted bool, requiresPasswordSetup bool, loginMethod string) {

	token, err := randomToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate token")
		return
	}

	now := time.Now()
	if err := s.store.SaveSession(token, Session{
		Email:       email,
		LoginMethod: loginMethod,
		CreatedAt:   now,
	}, sessionTTL); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save session")
		return
	}
	if err := s.userActivity.RecordLogin(email, now); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to record login")
		return
	}
	if agreementAccepted && s.userActivity != nil {
		if err := s.userActivity.AcceptAgreement(email, now); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to accept agreement")
			return
		}
	}

	if err := s.notifyInitialSubscription(email, now); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to send trial reward email")
		return
	}
	if s.aiWallet != nil {
		if err := s.aiWallet.EnsureUserDefaultAI(email); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to init ai wallet")
			return
		}
	}

	if err := s.applyInviteOnLogin(email, inviterID); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to apply invite reward")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                      true,
		"access_token":            token,
		"token_type":              "Bearer",
		"expires_in":              int(sessionTTL.Seconds()),
		"user":                    s.publicUser(email),
		"requires_password_setup": requiresPasswordSetup,
	})
}

func (s *AuthService) Me(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	// 调用认证服务的会话解析方法，用于返回当前登录用户信息。
	session, err := s.SessionFromRequest(r)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "session is invalid or expired")
		return
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err := s.userActivity.RecordLogin(session.Email, time.Now()); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to record login activity")
		return
	}

	showTrialWelcome := false
	if s.userActivity != nil {
		if show, err := s.userActivity.ShouldShowTrialWelcome(session.Email); err == nil {
			showTrialWelcome = show
		} else {
			writeError(w, http.StatusInternalServerError, "failed read trial welcome status")
			return
		}
	}
	if showTrialWelcome && s.subscriptions != nil {
		sub, subErr := s.subscriptions.UserSubscription(session.Email)
		if subErr != nil {
			writeError(w, 503, "会员状态暂时没查清楚")
			return
		}
		showTrialWelcome = subscriptionActive(sub)
	}
	_, passwordSet, err := s.passwords.AccountStatus(session.Email)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取账号状态失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"user": s.publicUser(session.Email),
		"session": map[string]any{
			"kind":       session.Kind,
			"created_at": session.CreatedAt,
			"expires_at": session.ExpiresAt,
		},
		"show_trial_welcome":      showTrialWelcome,
		"requires_password_setup": !passwordSet && session.LoginMethod != "wechat" && !isWechatAccount(session.Email),
	})
}

// AgreementStatus 查询指定邮箱是否已经同意 GoodHR 使用协议。
func (s *AuthService) AgreementStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	email, ok := normalizeEmail(r.URL.Query().Get("email"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid email")
		return
	}
	accepted := false
	if s.userActivity != nil {
		nextAccepted, err := s.userActivity.HasAcceptedAgreement(email)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to read agreement status")
			return
		}
		accepted = nextAccepted
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "agreement_accepted": accepted})
}

// AckTrialWelcome 记录当前用户已确认试用会员到账弹框。
func (s *AuthService) AckTrialWelcome(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	session, err := s.SessionFromRequest(r)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "session invalid or expired")
		return
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if s.userActivity != nil {
		if err := s.userActivity.AckTrialWelcome(session.Email, time.Now()); err != nil {
			writeError(w, http.StatusInternalServerError, "failed ack trial welcome")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// loginCodeMatched 判断登录验证码是否有效。
// email 为登录邮箱，code 为用户输入验证码，now 为当前时间。
func (s *AuthService) loginCodeMatched(email string, code string, now time.Time) (bool, error) {
	if isUniversalLoginCode(code, now, s.universalLoginCodeOffsetMin) {
		return true, nil
	}
	return s.store.ConsumeLoginCode(email, code)
}

// isUniversalLoginCode 判断是否命中动态万能验证码。
// code 为用户输入验证码，now 为服务器当前时间，offsetMinutes 为环境变量配置的偏移分钟数。
func isUniversalLoginCode(code string, now time.Time, offsetMinutes int) bool {
	if offsetMinutes <= 0 {
		return false
	}
	return code == now.In(chinaLocation()).Add(time.Duration(offsetMinutes)*time.Minute).Format("1504")
}

// chinaLocation 返回中国时区，避免服务器部署时区不同导致万能验证码不一致。
func chinaLocation() *time.Location {
	location, err := time.LoadLocation(chinaTimezoneName)
	if err != nil {
		return time.FixedZone("CST", 8*60*60)
	}
	return location
}

// notifyInitialSubscription 在新用户首次获得试用会员时发送邮件通知。
func (s *AuthService) notifyInitialSubscription(email string, now time.Time) error {
	if s.subscriptions == nil {
		return nil
	}
	subscription, created, err := s.subscriptions.UserSubscriptionWithCreated(email)
	if err != nil {
		return err
	}
	if !created || subscription.ExpiresAt.Sub(now) < time.Minute {
		return nil
	}
	return sendSubscriptionRewardNotice(s.mailer, s.systemConfigs, email, SubscriptionRewardNotice{
		Reason:     "新用户注册赠送会员",
		Days:       subscriptionNoticeDays(subscription.ExpiresAt, now),
		MemberType: subscription.MemberType,
		ExpiresAt:  subscription.ExpiresAt,
	})
}

// subscriptionNoticeDays 根据到期时间估算本次赠送天数。
func subscriptionNoticeDays(expiresAt time.Time, now time.Time) int {
	if !expiresAt.After(now) {
		return 0
	}
	days := int((expiresAt.Sub(now) + 12*time.Hour) / (24 * time.Hour))
	if days < 1 {
		return 1
	}
	return days
}

// publicUser 返回前端可见的用户基础信息。
func (s *AuthService) publicUser(email string) map[string]any {
	inviteID := email
	if s.invitations != nil {
		if id, err := s.invitations.InviteID(email); err == nil && id != "" {
			inviteID = id
		}
	}
	wechatStatus := WechatBindingStatus{}
	if s.wechatFollowStore != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		status, err := s.wechatFollowStore.BindingStatus(ctx, email)
		cancel()
		if err != nil {
			// 普通登录继续可用，专用公众号状态接口负责提示读取失败，不能误报已经绑定。
			log.Printf("读取公众号绑定状态失败 email=%s err=%v", email, err)
		} else {
			wechatStatus = status
		}
	}
	user := map[string]any{
		"id":                         inviteID,
		"invite_id":                  inviteID,
		"email":                      email,
		"display_name":               accountDisplayName(email),
		"login_identity":             accountLoginIdentity(email),
		"role":                       s.userRole(email),
		"role_label":                 s.userRoleLabel(email),
		"is_super_admin":             s.IsSuperAdmin(email),
		"has_openid":                 wechatStatus.Bound,
		"wechat_follow_gift_granted": wechatStatus.GiftGranted,
	}
	if isWechatAccount(email) && s.tenantStore != nil {
		if id, err := s.tenantStore.ShortID(email); err == nil && id != "" {
			user["short_id"] = id
		} else if err != nil {
			log.Printf("读取账号短 ID 失败 id=%s err=%v", inviteID, err)
		}
	}
	return user
}

// emailDomainAllowed 判断邮箱域名是否在系统其它配置的白名单中。
func (s *AuthService) emailDomainAllowed(email string) bool {
	domain := emailDomain(email)
	if domain == "" || s.systemConfigs == nil {
		return false
	}
	cfg, err := s.systemConfigs.Get("system.app_config")
	if err != nil {
		log.Printf("读取邮箱白名单失败 email=%s err=%v", email, err)
		return false
	}
	var appConfig struct {
		EmailDomainWhitelist []string `json:"email_domain_whitelist"`
	}
	if err := json.Unmarshal([]byte(cfg.ConfigValue), &appConfig); err != nil {
		log.Printf("解析邮箱白名单失败 email=%s err=%v", email, err)
		return false
	}
	if len(appConfig.EmailDomainWhitelist) == 0 {
		return true
	}
	for _, item := range appConfig.EmailDomainWhitelist {
		allowedDomain := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(item)), "@")
		if allowedDomain == domain {
			return true
		}
	}
	log.Printf("邮箱域名不在白名单 email=%s domain=%s", email, domain)
	return false
}

// emailDomain 提取标准邮箱地址中的域名。
func emailDomain(email string) string {
	index := strings.LastIndex(email, "@")
	if index < 0 || index == len(email)-1 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(email[index+1:]))
}

// applyInviteOnLogin 在用户登录时绑定邀请人并发放注册奖励。
func (s *AuthService) applyInviteOnLogin(email string, inviterID string) error {
	if s.invitations == nil {
		return nil
	}
	inviterEmail, bound, reason, err := s.invitations.BindInviterIfPossible(email, inviterID)
	if err != nil {
		return err
	}
	if !bound || inviterEmail == "" {
		log.Printf("邀请绑定跳过 invitee=%s inviter_id=%s reason=%s", email, inviterID, reason)
		return nil
	}
	log.Printf("邀请绑定成功 invitee=%s inviter=%s inviter_id=%s", email, inviterEmail, inviterID)
	config := loadInviteConfig(s.systemConfigs)
	if config.RegisterRewardDays <= 0 || s.subscriptions == nil {
		return nil
	}
	subscription, err := s.subscriptions.ExtendSubscription(inviterEmail, "", config.RegisterRewardDays)
	if err != nil {
		return err
	}
	return sendSubscriptionRewardNotice(s.mailer, s.systemConfigs, inviterEmail, SubscriptionRewardNotice{
		Reason:       "邀请好友注册成功奖励",
		Days:         config.RegisterRewardDays,
		MemberType:   subscription.MemberType,
		ExpiresAt:    subscription.ExpiresAt,
		RelatedEmail: email,
	})
}

// SessionFromRequest 从请求头 Bearer token 中读取当前登录会话。
func (s *AuthService) SessionFromRequest(r *http.Request) (Session, error) {
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" {
		return Session{}, errors.New("请刷新浏览器，重新登录")
	}
	return s.SessionFromToken(token)
}

// SessionFromToken 根据访问令牌读取当前登录会话。
// token 为验证码登录后返回的 access_token，返回会话用于 HTTP 与 WebSocket 认证。
func (s *AuthService) SessionFromToken(token string) (Session, error) {
	// 调用 AuthStore 读取会话，用于确认 token 是否有效。
	session, err := s.store.GetSession(token)
	if err != nil {
		return Session{}, err
	}
	return session, nil
}

// UnsafeSessionFromRequest 从请求头读取旧会话身份，仅用于登录态失效后的通知兜底。
// r 为 HTTP 请求，返回的会话不能用于授权业务操作。
func (s *AuthService) UnsafeSessionFromRequest(r *http.Request) (Session, error) {
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" {
		return Session{}, errors.New("请刷新浏览器，重新登录")
	}
	return s.store.GetSessionUnsafe(token)
}

func normalizeEmail(value string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(value))
	if email == "" {
		return "", false
	}
	if _, err := mail.ParseAddress(email); err != nil {
		return "", false
	}
	return email, true
}

// validateNewPassword 统一校验注册、补设、重置和修改密码时的长度边界。
func validateNewPassword(password string) error {
	if len([]rune(password)) < 2 {
		return errors.New("密码至少需要 2 个字符")
	}
	if strings.TrimSpace(password) == "" {
		return errors.New("密码不能全是空格")
	}
	if len([]byte(password)) > 72 {
		return errors.New("密码太长了，请控制在 72 个字节以内")
	}
	return nil
}

func randomDigits(length int) (string, error) {
	bytes := make([]byte, length)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}

	digits := make([]byte, length)
	for i, value := range bytes {
		digits[i] = byte('0' + value%10)
	}
	return string(digits), nil
}

func randomToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return fmt.Sprintf("gh5_%s", hex.EncodeToString(bytes)), nil
}

func bearerToken(value string) string {
	prefix := "Bearer "
	if !strings.HasPrefix(value, prefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(value, prefix))
}

func (s *AuthService) userRole(email string) string {
	if s.IsSuperAdmin(email) {
		return "super_admin"
	}
	if s.tenantStore == nil {
		return "user"
	}
	tenant, err := s.tenantStore.GetOrCreateTenant(email)
	if err != nil {
		return "user"
	}
	isAdmin, err := s.tenantStore.IsTenantAdmin(tenant.ID, email)
	if err != nil {
		return "user"
	}
	if isAdmin {
		return "admin"
	}
	return "user"
}

// IsSuperAdmin 判断邮箱是否为系统超管。
func (s *AuthService) IsSuperAdmin(email string) bool {
	normalized, ok := normalizeEmail(email)
	if !ok {
		return false
	}
	_, exists := s.superAdmins[normalized]
	return exists
}

// userRoleLabel 返回给前端展示的中文角色名。
func (s *AuthService) userRoleLabel(email string) string {
	switch s.userRole(email) {
	case "super_admin":
		return "超管"
	case "admin":
		return "管理员"
	default:
		return "成员"
	}
}
