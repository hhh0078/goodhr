// 本文件定义GoodTalent接收协议、受限集成配置和持久批次模型；岗位及推荐始终复用现有业务主体。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const gtPrefix = "/api/integrations/goodtalent/v1"
const gtJSONLimit = 2 << 20

var gtKinds = []string{"user_snapshots", "pipeline_nodes", "customers", "projects", "jobs", "candidates", "labels", "label_assignments", "notes", "recommendations", "recommendation_events", "files", "recommendation_documents", "file_links"}
var gtOrder = []string{"user_snapshots", "pipeline_nodes", "customers", "projects", "jobs", "candidates", "labels", "label_assignments", "files", "notes", "recommendations", "recommendation_events", "recommendation_documents", "file_links"}

// GoodTalentService 在专用授权下接收业务快照，不暴露任意SQL、磁盘路径或自动化指令。
type GoodTalentService struct {
	db                                           *sql.DB
	auth                                         *AuthService
	keyID, secret, instance, filesDir, publicURL string
	maxFile                                      int64
	localHTTP                                    bool
	// failAfter 仅由包内隔离测试设置，用于验证已提交部分业务后的真实撤回。
	failAfter int
	once      sync.Once
}

type gtRecord struct {
	Kind     string          `json:"entity_type"`
	ID       string          `json:"source_id"`
	Revision string          `json:"source_revision"`
	Digest   string          `json:"payload_sha256"`
	Raw      json.RawMessage `json:"payload"`
}
type gtChunk struct {
	Seq    int    `json:"chunk_seq"`
	Digest string `json:"chunk_sha256"`
	Count  int    `json:"record_count"`
}
type gtFile struct {
	ID     string `json:"source_file_id"`
	Size   int64  `json:"size"`
	Digest string `json:"sha256"`
}
type gtManifest struct {
	Counts map[string]int `json:"counts"`
	Chunks []gtChunk      `json:"chunks"`
	Files  []gtFile       `json:"files"`
	Bytes  int64          `json:"total_file_bytes"`
}
type gtAdmin struct {
	ID             string `json:"user_id"`
	Email          string `json:"email"`
	VerifiedAt     string `json:"email_verified_at,omitempty"`
	VerificationID string `json:"verification_id,omitempty"`
}
type gtPrepare struct {
	PhonePolicy string          `json:"candidate_phone_conflict_policy,omitempty"`
	Version     int             `json:"schema_version"`
	Instance    string          `json:"source_instance_id"`
	Tenant      string          `json:"source_tenant_id"`
	Admin       gtAdmin         `json:"source_admin"`
	Email       string          `json:"target_email"`
	Snapshot    string          `json:"snapshot_id"`
	Digest      string          `json:"snapshot_sha256"`
	Manifest    json.RawMessage `json:"manifest"`
}
type gtBatch struct {
	ID, Integration, Instance, SourceTenant, Actor, Tenant, User, Email, Snapshot, Digest, Status string
	Manifest                                                                                      gtManifest
	Approved                                                                                      sql.NullString
	ErrorCode, ErrorMessage, PhonePolicy                                                          string
}
type gtCustomerPlan struct {
	Action string `json:"resolution,omitempty"`
	Name   string `json:"customer_name,omitempty"`
	Code   string `json:"customer_code,omitempty"`
	Source string `json:"target_source_id,omitempty"`
}
type gtItem struct {
	gtRecord
	CustomerPlan                                                           gtCustomerPlan
	Payload                                                                map[string]any
	State, Table, Target, Fingerprint, Resolution, ErrorCode, ErrorMessage string
	PhoneTarget                                                            string
	Created                                                                bool
}
type gtError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
	Status  int    `json:"-"`
}

// Error 返回不含候选人原文和凭证的迁移说明。
func (e *gtError) Error() string { return e.Message }

// gtFail 生成稳定业务错误，细节由调用方仅补充来源编号和字段名。
func gtFail(status int, code, message string) error {
	return &gtError{Code: code, Message: message, Status: status}
}

// gtReply 按双方统一data包装返回已落库结果。
func gtReply(w http.ResponseWriter, status int, data any) {
	writeJSON(w, status, map[string]any{"ok": true, "data": data})
}

// gtWriteError 不向发送端或浏览器泄露SQL内容、简历正文和密钥。
func gtWriteError(w http.ResponseWriter, err error) {
	var business *gtError
	if !errors.As(err, &business) {
		business = &gtError{Code: "INTERNAL_ERROR", Message: "迁移暂时没接稳，请稍后再试", Status: 500}
	}
	writeJSON(w, business.Status, map[string]any{"ok": false, "error": business})
}

// NewGoodTalentService 从服务器环境开启专用接收，缺少数据库或集成配置时保持关闭。
func NewGoodTalentService(db *sql.DB, auth *AuthService) *GoodTalentService {
	if os.Getenv("GOODHR_GOODTALENT_ENABLED") != "true" {
		s := &GoodTalentService{db: db, auth: auth}
		s.diskConfig()
		return s
	}
	return &GoodTalentService{db: db, auth: auth, keyID: os.Getenv("GOODHR_GOODTALENT_KEY_ID"), secret: os.Getenv("GOODHR_GOODTALENT_SECRET"), instance: os.Getenv("GOODHR_GOODTALENT_SOURCE_INSTANCE"), filesDir: os.Getenv("GOODHR_GOODTALENT_FILES_DIR"), publicURL: strings.TrimRight(os.Getenv("GOODHR_GOODTALENT_PUBLIC_URL"), "/"), maxFile: int64(envInt("GOODHR_GOODTALENT_MAX_FILE_MIB", 20)) << 20, localHTTP: os.Getenv("GOODHR_GOODTALENT_ALLOW_LOCAL_HTTP") == "true"}
}

// available 在接收任何数据前检查私有持久目录和独立集成凭证，不能退回内存模式。
func (s *GoodTalentService) available() error {
	if s == nil || s.db == nil || s.keyID == "" || len(s.secret) < 32 || s.instance == "" || !filepath.IsAbs(s.filesDir) || s.maxFile < 1 {
		return gtFail(503, "INTEGRATION_UNAVAILABLE", "接收服务还没配置好，请稍后再试")
	}
	if err := os.MkdirAll(s.filesDir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(s.filesDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return gtFail(503, "STORAGE_UNAVAILABLE", "私有附件目录暂时不可用")
	}
	return nil
}

// loadBatch 只按规范批次编号读取；所有调用者还必须在同一事务校验目标权限和集成归属。
func (s *GoodTalentService) loadBatch(ctx context.Context, tx *sql.Tx, id string, lock bool) (gtBatch, error) {
	b := gtBatch{}
	var raw []byte
	query := `SELECT id::text,integration_id,source_instance,source_tenant,source_actor,target_tenant::text,target_user::text,target_email,snapshot_id,snapshot_hash,status,manifest,approved_by::text,error_code,error_message,candidate_phone_conflict_policy FROM goodtalent_batches WHERE id::text=$1`
	if lock {
		query += " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, query, id).Scan(&b.ID, &b.Integration, &b.Instance, &b.SourceTenant, &b.Actor, &b.Tenant, &b.User, &b.Email, &b.Snapshot, &b.Digest, &b.Status, &raw, &b.Approved, &b.ErrorCode, &b.ErrorMessage, &b.PhonePolicy)
	if errors.Is(err, sql.ErrNoRows) {
		return b, gtFail(404, "BATCH_NOT_FOUND", "这次迁移批次暂时找不到")
	}
	if err == nil {
		err = json.Unmarshal(raw, &b.Manifest)
	}
	return b, err
}

// approved 在持锁事务内重查授权人和接收账号仍属于冻结的团队，拒绝过期权限。
func (s *GoodTalentService) approved(ctx context.Context, tx *sql.Tx, b gtBatch) error {
	if !b.Approved.Valid {
		return gtFail(403, "TARGET_APPROVAL_REQUIRED", "请先由接收团队管理员确认")
	}
	var user string
	err := tx.QueryRowContext(ctx, `SELECT a.id::text FROM users a JOIN users receiver ON receiver.id=$3 WHERE a.id=$1 AND a.tenant_id=$2 AND a.role='admin' AND a.status='active' AND receiver.tenant_id=$2 AND receiver.status='active' FOR SHARE OF a,receiver`, b.Approved.String, b.Tenant, b.User).Scan(&user)
	if errors.Is(err, sql.ErrNoRows) {
		return gtFail(403, "TARGET_PERMISSION_DENIED", "接收授权已变化，请重新确认目标团队")
	}
	return err
}

// gtPayload 解码已核实摘要的来源载荷，ID必须由协议以字符串表示。
func gtPayload(raw []byte) (map[string]any, error) {
	var p map[string]any
	err := json.Unmarshal(raw, &p)
	if p == nil && err == nil {
		err = gtFail(422, "INVALID_RECORD", "来源记录内容为空")
	}
	return p, err
}

// gtText 仅读取文字，不把JSON数字偷偷转换成业务编号。
func gtText(p map[string]any, key string) string { value, _ := p[key].(string); return value }

// gtTime 保留实际历史发生时间，缺失时才使用来源创建时间或当前时间。
func gtTime(p map[string]any, keys ...string) time.Time {
	for _, key := range keys {
		if value, err := time.Parse(time.RFC3339Nano, gtText(p, key)); err == nil {
			return value
		}
	}
	return time.Now().UTC()
}
