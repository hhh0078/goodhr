// 本文件约束单次简历导出的条数、文本量和并发数，并把续传位置绑定到当前账号与筛选条件。
package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

const (
	candidateExportRows = 10000
	// 特别长的字段提前分批，避免少数超长简历占用大量压缩缓冲区。
	candidateExportBytes  = 8 << 20
	candidateExportHeader = "X-GoodHR-Export"
)

var (
	errExportHasMore = errors.New("本批已满")
	errExportRestart = errors.New("导出条件或账号已变化，请重新开始导出。")
	errExportLegacy  = errors.New("匹配的简历较多，请刷新页面后分批导出。")
	errExportCell    = errors.New("有字段超过 Excel 单元格容量，请减少导出项或缩小筛选范围。")
)

type candidateExportGate struct {
	mu     sync.Mutex
	active map[string]bool
}

// acquire 同一账号同时只生成一份文件，每个服务实例最多两份，为日常查询留出连接。
func (g *candidateExportGate) acquire(actor string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.active) >= 2 || g.active[actor] {
		return false
	}
	if g.active == nil {
		g.active = make(map[string]bool)
	}
	g.active[actor] = true
	return true
}

// release 在下载、取消、超时和失败后都归还名额，不保留账号历史。
func (g *candidateExportGate) release(actor string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.active, actor)
}

type candidateExportCursor struct {
	CreatedAt time.Time `json:"at"`
	ID        string    `json:"id"`
	Key       string    `json:"key"`
}

type candidateExportPage struct {
	Query  PositionCandidateQuery
	Fields []string
	After  candidateExportCursor
}

type candidateExportFile struct {
	content *bytes.Buffer
	Count   int    `json:"count"`
	Next    string `json:"next_cursor"`
}

// cursorKey 用查询上下文和末行位置校验批次匹配，每次请求仍由服务端重新核验团队与权限。
func (page candidateExportPage) cursorKey(tenant string, last candidateExportCursor) string {
	return candidateFingerprint([]any{tenant, page.Query, page.Fields, last.CreatedAt, last.ID})
}

// page 校验分页位置，拒绝在两批之间更换账号、日期、筛选条件或列，游标不携带候选人姓名和联系方式。
func (in candidateExportRequest) page(scope CandidateLibraryScope) (candidateExportPage, error) {
	q, err := in.query(scope)
	page := candidateExportPage{Query: q, Fields: in.Fields}
	if err != nil || in.Cursor == "" {
		return page, err
	}
	if !in.Batch || len(in.Cursor) > 1024 {
		return page, errExportRestart
	}
	raw, err := base64.RawURLEncoding.DecodeString(in.Cursor)
	if err != nil || json.Unmarshal(raw, &page.After) != nil {
		return page, errExportRestart
	}
	c := page.After
	if c.ID == "" || len(c.ID) > 128 || c.CreatedAt.IsZero() || c.Key != page.cursorKey(scope.TenantID, c) {
		return page, errExportRestart
	}
	return page, nil
}

// nextCursor 记录最后一条已写入的数据，下一批从该时间和编号之后开始，避免多份同时入库时重复或遗漏。
func (page candidateExportPage) nextCursor(tenant string, last candidateExportCursor) (string, error) {
	last.Key = page.cursorKey(tenant, last)
	raw, err := json.Marshal(last)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
