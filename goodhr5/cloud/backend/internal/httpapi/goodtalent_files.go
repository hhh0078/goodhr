// 本文件流式校验和保存私有迁移附件，只通过团队授权下载，不请求任何来源URL。
package httpapi

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// filePath 仅使用数据库生成的UUID和已校验摘要定位文件，禁止来源路径参与拼接。
func (s *GoodTalentService) filePath(batch, digest string) (string, error) {
	if !filepath.IsAbs(s.filesDir) {
		return "", gtFail(503, "STORAGE_UNAVAILABLE", "私有附件目录还未配置")
	}
	if !gtHex(strings.ReplaceAll(batch, "-", ""), 16) || !gtHex(digest, 32) {
		return "", gtFail(422, "INVALID_FILE", "文件编号格式没对应上")
	}
	dir := filepath.Join(s.filesDir, batch)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", gtFail(503, "STORAGE_UNAVAILABLE", "附件目录暂时不可用")
	}
	return filepath.Join(dir, digest), nil
}

// putFile 在批次行锁内写临时文件，核对真实字节数与摘要后原子替换；重复上传同内容保持幂等。
func (s *GoodTalentService) putFile(r *http.Request, tx *sql.Tx, b gtBatch, id string) error {
	var digest string
	var size int64
	var verified bool
	err := tx.QueryRowContext(r.Context(), `SELECT digest,size_bytes,verified FROM goodtalent_files WHERE batch_id=$1 AND source_id=$2 AND NOT removed FOR UPDATE`, b.ID, id).Scan(&digest, &size, &verified)
	if errors.Is(err, sql.ErrNoRows) {
		return gtFail(422, "FILE_NOT_OWNED", "这个文件不在本批已授权清单里")
	}
	if err != nil {
		return err
	}
	if gtContains([]string{"rolling_back", "rolled_back", "rollback_conflict", "cancelled", "expired"}, b.Status) {
		return gtFail(409, "BATCH_STATE_CONFLICT", "本批已封住上传，请查看撤回结果")
	}
	if b.Status != "uploading" && !verified {
		return gtFail(409, "BATCH_STATE_CONFLICT", "本批已结束附件上传")
	}
	if size > s.maxFile {
		return gtFail(413, "FILE_TOO_LARGE", "附件超出接收限制，请先调整清单")
	}
	if r.Header.Get("X-GoodHR-Content-SHA256") != digest {
		return gtFail(422, "FILE_HASH_MISMATCH", "附件声明摘要与清单不一致")
	}
	if r.ContentLength >= 0 && r.ContentLength != size {
		return gtFail(422, "FILE_SIZE_MISMATCH", "附件长度与清单不一致")
	}
	path, err := s.filePath(b.ID, digest)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".upload-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(r.Body, size+1))
	if err != nil {
		return err
	}
	if n != size || hex.EncodeToString(hash.Sum(nil)) != digest {
		return gtFail(422, "FILE_HASH_MISMATCH", "附件没有完整传到，请重新上传这一个文件")
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = os.Rename(file.Name(), path); err != nil {
		return err
	}
	_, err = tx.ExecContext(r.Context(), `UPDATE goodtalent_files SET verified=true WHERE batch_id=$1 AND source_id=$2`, b.ID, id)
	return err
}

// recordAccess 复核当前用户的团队和实际负责人，管理员才可跨负责人查看完整业务资料。
func (s *GoodTalentService) recordAccess(r *http.Request, tx *sql.Tx, kind, id string) (string, error) {
	session, err := s.webSession(r)
	if err != nil {
		return "", err
	}
	var tenant, role, email string
	err = tx.QueryRowContext(r.Context(), `SELECT tenant_id::text,role,email FROM users WHERE lower(email)=lower($1) AND status='active' FOR SHARE`, session.Email).Scan(&tenant, &role, &email)
	if err != nil {
		return "", gtFail(403, "TARGET_PERMISSION_DENIED", "当前账号暂时不能查看这份资料")
	}
	var owner string
	switch kind {
	case "candidates":
		err = tx.QueryRowContext(r.Context(), `SELECT u.email FROM candidate_profiles t JOIN users u ON u.id=t.created_by_user_id WHERE t.id::text=$1 AND t.tenant_id=$2 FOR SHARE OF t,u`, id, tenant).Scan(&owner)
	case "jobs":
		err = tx.QueryRowContext(r.Context(), `SELECT u.email FROM positions t JOIN users u ON u.id=t.user_id WHERE t.id::text=$1 AND u.tenant_id=$2 FOR SHARE OF t,u`, id, tenant).Scan(&owner)
	case "customers":
		err = tx.QueryRowContext(r.Context(), `SELECT owner_email FROM headhunter_customers WHERE id=$1 AND tenant_id=$2 FOR SHARE`, id, tenant).Scan(&owner)
	case "projects":
		err = tx.QueryRowContext(r.Context(), `SELECT owner_email FROM headhunter_projects WHERE id::text=$1 AND tenant_id=$2 FOR SHARE`, id, tenant).Scan(&owner)
	case "recommendations":
		err = tx.QueryRowContext(r.Context(), `SELECT u.email FROM candidate_recommendations t JOIN candidate_profiles c ON c.id=t.candidate_id JOIN users u ON u.id=c.created_by_user_id WHERE t.id::text=$1 AND t.tenant_id=$2 FOR SHARE OF t,u`, id, tenant).Scan(&owner)
	default:
		return "", gtFail(404, "NOT_FOUND", "这类资料暂时没有独立入口")
	}
	if err != nil || (role != "admin" && !strings.EqualFold(owner, email)) {
		return "", gtFail(404, "NOT_FOUND", "这份资料暂时找不到")
	}
	return tenant, nil
}

// recordView 为原始业务字段、独立项目和关联附件提供只读查看，不暴露其他团队快照。
func (s *GoodTalentService) recordView(w http.ResponseWriter, r *http.Request, kind, id string) {
	if r.Method != "GET" {
		gtWriteError(w, gtFail(405, "METHOD_NOT_ALLOWED", "这个入口仅支持查看"))
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	defer tx.Rollback()
	tenant, err := s.recordAccess(r, tx, kind, id)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	rows, err := tx.QueryContext(r.Context(), `SELECT i.payload FROM goodtalent_items i JOIN goodtalent_batches b ON b.id=i.batch_id WHERE b.target_tenant=$1 AND i.entity_type=$2 AND i.target_id=$3 AND i.state IN ('created','reused','preserved') ORDER BY b.created_at,i.source_id`, tenant, kind, id)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	sources := []any{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			break
		}
		p, e := gtPayload(raw)
		if e != nil {
			err = e
			break
		}
		sources = append(sources, p)
	}
	if rowErr := rows.Err(); err == nil {
		err = rowErr
	}
	rows.Close()
	if err != nil {
		gtWriteError(w, err)
		return
	}
	rows, err = tx.QueryContext(r.Context(), `SELECT l.id::text,l.payload FROM goodtalent_file_links l WHERE l.tenant_id=$1 AND l.entity_type=$2 AND l.entity_id=$3 UNION ALL SELECT d.id::text,d.payload FROM goodtalent_documents d WHERE d.tenant_id=$1 AND $2='recommendations' AND d.recommendation_id::text=$3`, tenant, kind, id)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	files := []any{}
	for rows.Next() {
		var link string
		var raw []byte
		if err = rows.Scan(&link, &raw); err != nil {
			break
		}
		var p any
		if err = json.Unmarshal(raw, &p); err != nil {
			break
		}
		files = append(files, map[string]any{"id": link, "payload": p, "download_url": gtPrefix + "/file-links/" + link})
	}
	if rowErr := rows.Err(); err == nil {
		err = rowErr
	}
	rows.Close()
	if err != nil {
		gtWriteError(w, err)
		return
	}
	rows, err = tx.QueryContext(r.Context(), `SELECT content,author_name,occurred_at::text FROM goodtalent_business_notes WHERE tenant_id=$1 AND entity_type=$2 AND entity_id=$3 ORDER BY occurred_at,created_at,id`, tenant, kind, id)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	notes := []any{}
	for rows.Next() {
		var content, name, at string
		if err = rows.Scan(&content, &name, &at); err != nil {
			break
		}
		notes = append(notes, map[string]any{"content": content, "author_name": name, "occurred_at": at})
	}
	if rowErr := rows.Err(); err == nil {
		err = rowErr
	}
	if rowErr := rows.Err(); err == nil {
		err = rowErr
	}
	rows.Close()
	if err != nil {
		gtWriteError(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		gtWriteError(w, err)
		return
	}
	gtReply(w, 200, map[string]any{"sources": sources, "files": files, "notes": notes})
}

// download 以当前网页登录和父实体权限读取本地已验证文件，外链仅由前端明确打开。
func (s *GoodTalentService) download(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != "GET" {
		gtWriteError(w, gtFail(405, "METHOD_NOT_ALLOWED", "这个入口仅支持下载"))
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	defer tx.Rollback()
	var batch, digest, name, kind, target string
	var size int64
	err = tx.QueryRowContext(r.Context(), `SELECT f.batch_id::text,f.digest,f.file_name,f.size_bytes,l.entity_type,l.entity_id FROM goodtalent_file_links l JOIN goodtalent_files f ON f.batch_id=l.batch_id AND f.source_id=l.file_source_id WHERE l.id::text=$1 AND f.verified AND NOT f.removed UNION ALL SELECT f.batch_id::text,f.digest,f.file_name,f.size_bytes,'recommendations',d.recommendation_id::text FROM goodtalent_documents d JOIN goodtalent_files f ON f.batch_id=d.batch_id AND f.source_id=d.file_source_id WHERE d.id::text=$1 AND f.verified AND NOT f.removed`, id).Scan(&batch, &digest, &name, &size, &kind, &target)
	if err != nil {
		gtWriteError(w, gtFail(404, "FILE_NOT_FOUND", "附件暂时找不到"))
		return
	}
	if _, err = s.recordAccess(r, tx, kind, target); err != nil {
		gtWriteError(w, err)
		return
	}
	path, err := s.filePath(batch, digest)
	if err != nil {
		gtWriteError(w, err)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		gtWriteError(w, gtFail(404, "FILE_NOT_FOUND", "附件暂时无法读取"))
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		gtWriteError(w, gtFail(409, "FILE_HASH_MISMATCH", "附件需重新核验"))
		return
	}
	if err = tx.Commit(); err != nil {
		gtWriteError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(firstNonEmpty(name, "附件"))}))
	http.ServeContent(w, r, name, info.ModTime(), file)
}
