// 本文件处理集成签名、防重放、授权分流和协议路由；网页登录确认不使用源端集成密钥。
package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// gtSHA 对原始正文计算摘要，禁止重新序列化JSON再校验签名。
func gtSHA(raw []byte) string { digest := sha256.Sum256(raw); return hex.EncodeToString(digest[:]) }

// gtHex 验证固定长度的小写十六进制内容。
func gtHex(value string, n int) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == n && strings.ToLower(value) == value
}

// signed 绑定真实RequestURI和正文摘要，并在PostgreSQL原子消费每次尝试的随机数。
func (s *GoodTalentService) signed(r *http.Request) error {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" && !(s.localHTTP && net.ParseIP(host).IsLoopback()) {
		return gtFail(403, "HTTPS_REQUIRED", "迁移传输需要HTTPS")
	}
	key, stamp, nonce, digest := r.Header.Get("X-GoodHR-Integration-Key-Id"), r.Header.Get("X-GoodHR-Timestamp"), r.Header.Get("X-GoodHR-Nonce"), r.Header.Get("X-GoodHR-Content-SHA256")
	unix, err := strconv.ParseInt(stamp, 10, 64)
	if key != s.keyID || err != nil || time.Since(time.Unix(unix, 0)).Abs() > 300*time.Second || !gtHex(nonce, 16) || !gtHex(digest, 32) {
		return gtFail(401, "INVALID_SIGNATURE", "迁移凭证或请求时间不匹配")
	}
	mac := hmac.New(sha256.New, []byte(s.secret))
	_, _ = io.WriteString(mac, strings.Join([]string{r.Method, r.RequestURI, stamp, nonce, digest}, "\n"))
	signature, err := base64.StdEncoding.DecodeString(r.Header.Get("X-GoodHR-Signature"))
	if err != nil || !hmac.Equal(signature, mac.Sum(nil)) {
		return gtFail(401, "INVALID_SIGNATURE", "迁移请求签名没核对上")
	}
	_, err = s.db.ExecContext(r.Context(), `DELETE FROM goodtalent_nonces WHERE used_at < now()-interval '11 minutes'`)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(r.Context(), `INSERT INTO goodtalent_nonces(integration_id,nonce) VALUES($1,$2) ON CONFLICT DO NOTHING`, s.keyID, nonce)
	if err != nil {
		return err
	}
	count, _ := result.RowsAffected()
	if count != 1 {
		return gtFail(401, "NONCE_REPLAY", "这次请求已接收过，请换新随机数查询回执")
	}
	return nil
}

// gtReadBody 仅读取有界原始JSON正文并核对已签名摘要。
func gtReadBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, gtJSONLimit))
	if err != nil {
		return nil, gtFail(413, "FIELD_TOO_LARGE", "这批内容超出分片限制，请缩小后再传")
	}
	if gtSHA(raw) != r.Header.Get("X-GoodHR-Content-SHA256") {
		return nil, gtFail(422, "BODY_HASH_MISMATCH", "实际正文与声明摘要不一致")
	}
	if len(raw) == 0 {
		return []byte("{}"), nil
	}
	if !json.Valid(raw) {
		return nil, gtFail(400, "INVALID_JSON", "这批数据格式没读完整")
	}
	return raw, nil
}

// webSession 只接受有效的普通网页登录，插件或旧失效会话不能批准迁移或下载私有文件。
func (s *GoodTalentService) webSession(r *http.Request) (Session, error) {
	session, err := s.auth.SessionFromRequest(r)
	if err != nil || session.Email == "" || (session.Kind != "" && session.Kind != "web") {
		return Session{}, gtFail(401, "WEB_SESSION_REQUIRED", "请先登录GoodHR接收账号")
	}
	return session, nil
}

// ServeHTTP 对上传使用集成签名，对批准及查看使用当前目标团队身份，不开放任意表操作。
func (s *GoodTalentService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s == nil || s.db == nil {
		gtWriteError(w, gtFail(503, "STORAGE_UNAVAILABLE", "数据库暂时不可用"))
		return
	}
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, gtPrefix), "/")
	parts := strings.Split(path, "/")
	if len(parts) == 3 && parts[0] == "records" {
		s.recordView(w, r, parts[1], parts[2])
		return
	}
	if len(parts) == 2 && parts[0] == "file-links" {
		s.download(w, r, parts[1])
		return
	}
	if parts[0] != "batches" || len(parts) > 4 {
		gtWriteError(w, gtFail(404, "NOT_FOUND", "这个迁移入口暂时没找到"))
		return
	}
	if len(parts) == 3 && parts[2] == "approve" {
		s.approve(w, r, parts[1])
		return
	}
	web := (r.Method == http.MethodGet || (r.Method == http.MethodPost && len(parts) == 3 && parts[2] == "rollback")) && r.Header.Get("Authorization") != ""
	if web {
		if _, err := s.webSession(r); err != nil {
			gtWriteError(w, err)
			return
		}
	} else if err := s.available(); err != nil {
		gtWriteError(w, err)
		return
	} else if err := s.signed(r); err != nil {
		gtWriteError(w, err)
		return
	}
	if r.Method == http.MethodGet && !web && (r.ContentLength > 0 || r.Header.Get("X-GoodHR-Content-SHA256") != gtSHA(nil)) {
		gtWriteError(w, gtFail(422, "BODY_HASH_MISMATCH", "进度查询不应包含正文"))
		return
	}
	var raw []byte
	var err error
	if r.Method == http.MethodPost {
		if web {
			raw, err = io.ReadAll(http.MaxBytesReader(w, r.Body, gtJSONLimit))
			if err == nil && len(raw) > 0 && !json.Valid(raw) {
				err = gtFail(400, "INVALID_JSON", "请求内容没读完整")
			}
		} else {
			raw, err = gtReadBody(w, r)
		}
		if err != nil {
			gtWriteError(w, err)
			return
		}
	}
	if len(parts) == 1 && r.Method == http.MethodPost {
		s.prepare(w, r, raw)
		return
	}
	if len(parts) < 2 {
		gtWriteError(w, gtFail(405, "METHOD_NOT_ALLOWED", "请按迁移协议提交批次"))
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	defer tx.Rollback()
	b, err := s.loadBatch(r.Context(), tx, parts[1], true)
	if err == nil && !web && (b.Integration != s.keyID || b.Instance != s.instance) {
		err = gtFail(404, "BATCH_NOT_FOUND", "这次迁移批次暂时找不到")
	}
	if err == nil && web {
		session, _ := s.webSession(r)
		err = s.webBatch(r, tx, b, session.Email)
	}
	if err != nil {
		gtWriteError(w, err)
		return
	}
	if len(parts) == 2 && r.Method == http.MethodGet {
		if err = tx.Commit(); err == nil {
			s.replyStatus(w, r, b.ID)
		} else {
			gtWriteError(w, err)
		}
		return
	}
	if err = s.approved(r.Context(), tx, b); err != nil {
		gtWriteError(w, err)
		return
	}
	if len(parts) == 4 && parts[2] == "files" && r.Method == http.MethodPut {
		err = s.putFile(r, tx, b, parts[3])
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			gtWriteError(w, err)
		} else {
			gtReply(w, 200, map[string]any{"source_file_id": parts[3], "verified": true})
		}
		return
	}
	if len(parts) != 3 || r.Method != http.MethodPost {
		gtWriteError(w, gtFail(405, "METHOD_NOT_ALLOWED", "这个迁移操作暂不支持"))
		return
	}
	switch parts[2] {
	case "items":
		err = s.receive(r.Context(), tx, b, raw)
	case "validate":
		err = s.validate(r.Context(), tx, b)
	case "resolutions":
		err = s.resolve(r.Context(), tx, b, raw)
	case "finalize":
		if b.Status != "ready" && b.Status != "importing" && b.Status != "completed" && b.Status != "partial_failed" {
			err = gtFail(409, "BATCH_STATE_CONFLICT", "先完成校验和重复项确认，再开始导入")
		} else if b.Status != "completed" && b.Status != "importing" {
			_, err = tx.ExecContext(r.Context(), `UPDATE goodtalent_batches SET status='importing',lease_until=NULL,error_code='',error_message='',updated_at=now() WHERE id=$1`, b.ID)
		}
	case "rollback":
		_, err = tx.ExecContext(r.Context(), `UPDATE goodtalent_batches SET status='rolling_back',lease_until=NULL,updated_at=now() WHERE id=$1 AND status<>'rolled_back'`, b.ID)
	default:
		err = gtFail(404, "NOT_FOUND", "这个迁移操作暂时没找到")
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		gtWriteError(w, err)
		return
	}
	s.replyStatus(w, r, b.ID)
}

// webBatch 在读取回执时重查当前账号与冻结的接收团队，不按浏览器tenantId授权。
func (s *GoodTalentService) webBatch(r *http.Request, tx *sql.Tx, b gtBatch, email string) error {
	var id string
	err := tx.QueryRowContext(r.Context(), `SELECT id::text FROM users WHERE lower(email)=lower($1) AND tenant_id=$2 AND role='admin' AND status='active' FOR SHARE`, email, b.Tenant).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return gtFail(403, "TARGET_PERMISSION_DENIED", "这个批次需要接收团队管理员查看")
	}
	return err
}
