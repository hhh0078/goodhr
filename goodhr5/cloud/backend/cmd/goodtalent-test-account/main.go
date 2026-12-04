// 本命令从权限受限的本地配置文件创建独立迁移测试团队，拒绝覆盖已有账号，绝不输出密码或集成密钥。
package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"

	_ "github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
	"goodhr5/cloud/backend/internal/httpapi"
)

// main 只接受0600配置文件，默认仅允许本机隔离库，真实环境必须显式指定经授权的测试账号创建模式。
func main() {
	if len(os.Args) != 2 {
		log.Fatal("请传入0600配置文件路径")
	}
	path := os.Args[1]
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		log.Fatal("配置文件必须为仅本人可读写的普通文件")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		log.Fatal("读取测试配置失败")
	}
	var p struct {
		DSN      string `json:"dsn"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Name     string `json:"team_name"`
		Live     bool   `json:"allow_live_test_account"`
	}
	if json.Unmarshal(raw, &p) != nil || !strings.Contains(p.Email, "@") || len(p.Password) < 24 || p.Name == "" {
		log.Fatal("测试配置不完整")
	}
	if !p.Live && !strings.Contains(p.DSN, "127.0.0.1") && !strings.Contains(p.DSN, "localhost") {
		log.Fatal("默认只允许本机隔离数据库")
	}
	db, err := sql.Open("postgres", p.DSN)
	if err != nil {
		log.Fatal("数据库配置不可用")
	}
	defer db.Close()
	if err = httpapi.RunMigrations(db); err != nil {
		log.Fatal("数据库结构准备失败：", err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(p.Password), bcrypt.DefaultCost)
	if err != nil {
		log.Fatal("密码摘要生成失败")
	}
	tx, err := db.Begin()
	if err != nil {
		log.Fatal("数据库事务未启动")
	}
	defer tx.Rollback()
	var exists bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM users WHERE lower(email)=lower($1))`, p.Email).Scan(&exists); err != nil || exists {
		log.Fatal("账号已存在或无法确认，未修改任何账号")
	}
	var tenant, user string
	if err = tx.QueryRow(`INSERT INTO tenants(name,owner_email) VALUES($1,$2) RETURNING id::text`, p.Name, strings.ToLower(p.Email)).Scan(&tenant); err != nil {
		log.Fatal("测试团队创建失败")
	}
	if err = tx.QueryRow(`INSERT INTO users(email,tenant_id,role,status,password_hash) VALUES($1,$2,'admin','active',$3) RETURNING id::text`, strings.ToLower(p.Email), tenant, string(hash)).Scan(&user); err != nil {
		log.Fatal("测试账号创建失败")
	}
	if err = tx.Commit(); err != nil {
		log.Fatal("创建事务未提交")
	}
	fmt.Printf("测试邮箱=%s 团队=%s 用户=%s\n", p.Email, tenant, user)
}
