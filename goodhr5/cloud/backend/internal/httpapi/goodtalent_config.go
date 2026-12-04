// 本文件读取服务器私有集成配置，复用生产已持久挂载的日志目录子目录；配置及附件不作为日志或缓存清理。
package httpapi

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
)

type gtDiskConfig struct {
	Enabled    bool   `json:"enabled"`
	Key        string `json:"key_id"`
	Secret     string `json:"secret"`
	Instance   string `json:"source_instance_id"`
	PublicURL  string `json:"public_url"`
	FilesDir   string `json:"files_dir"`
	MaxFileMiB int64  `json:"max_file_mib"`
}

// diskConfig 只读普通0600文件和0700父目录，缺失配置保持关闭，不把密钥写入日志或返回值。
func (s *GoodTalentService) diskConfig() {
	path := firstNonEmpty(os.Getenv("GOODHR_GOODTALENT_CONFIG_FILE"), "logs/.goodtalent/integration.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return
	}
	parent, err := os.Lstat(filepath.Dir(path))
	if err != nil || !parent.IsDir() || parent.Mode().Perm()&0077 != 0 {
		return
	}
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	var cfg gtDiskConfig
	decoder := json.NewDecoder(io.LimitReader(file, 65537))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&cfg) != nil || cfg.Key == "" || len(cfg.Secret) < 32 || cfg.Instance == "" || !filepath.IsAbs(cfg.FilesDir) {
		return
	}
	s.publicURL, s.filesDir = cfg.PublicURL, cfg.FilesDir
	if !cfg.Enabled {
		return
	}
	s.keyID, s.secret, s.instance = cfg.Key, cfg.Secret, cfg.Instance
	s.maxFile = cfg.MaxFileMiB << 20
	if s.maxFile == 0 {
		s.maxFile = 20 << 20
	}
}
