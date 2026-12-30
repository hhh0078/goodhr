<!-- 文件作用说明：记录 Windows 6.3.6.2 的版本来源、空间检查、下载验证和生产配置恢复位置。 -->

# Windows 6.3.6.2 发布记录

2026 年 12 月 30 日，Windows x64 从 6.3.6.1 升至 6.3.6.2。控制台判定本次更新为可选，Mac 继续使用 6.3.6.1。升级前请停止招聘任务，退出 GoodHR 和招聘浏览器，确保原安装盘至少有 2 GB 可用空间。

## 构建与验收

- 从 Gitee 主分支提交 `fddd696a8ded54126c95faf793cb00ed08a4dd16` 的独立工作目录执行 `package-tools/package-windows.bat 6.3.6.2 build`。核对生产服务地址、Windows x64 架构、提交号和 `vcs.modified=false`。用独立目录和端口启动成品，健康检查返回 `ok` 和 `6.3.6.2`。
- 13 项专项测试通过，覆盖安装器选盘规则、下载前和解压后空间不足时保留正在运行的程序、OCR 组件、BOSS 当前页消息入口复查及首轮卡片评分。选盘规则通过脚本检查验证，未执行覆盖安装或操作真实招聘账号。
- 首次全量测试时，C 盘可用空间低于组件安装要求，5 项测试被拦截。将临时目录改到 D 盘后，路径中混用两种分隔符造成 2 项目录比较失败。用 PowerShell 的 `Resolve-Path` 取得 Windows 本机路径，设置当前进程的 `GOTMPDIR`、`TEMP`、`TMP` 后重跑，Go 默认测试 43 个包和 `go vet ./...` 全部通过。未修改测试或空间阈值。
- Worker 测试通过 408 项，跳过真实 Firefox 落点、Mac 语言包和 Camoufox 扩展升级 3 项。Mac arm64 和 amd64 仅交叉编译通过，未在 Mac 真机验证。

## 下载与生产配置

- [Windows ZIP](https://oss2.58it.cn/goodhr-local-agent-v6.3.6.2-windows-x64-ce323d9c.zip) 共 27,147,162 字节，SHA-256 为 `ce323d9c3d529440487102a182725c164fe61c18ca9cc71a811acbf32de4681d`。本机核对 ZIP 的 CRC 和内容。实际更新器从公网完整下载并解压，下载前和解压后的空间复查通过，安装器和教程图片摘要与本地一致。安装器 SHA-256 为 `2404ab3fb3cd5c89881e6fd38e503f08cd822f29da3aa7db91c09b8f80375305`。
- [更新接口](https://goodhr.58it.cn/api/system/local-agent-updates)、[官网下载页](https://goodhr.58it.cn/download) 和安装包均返回 HTTP 200。通过控制台版本选择函数验证两端下载地址。新增 1 条 Windows 记录，原 41 条记录和顺序全部保留。
- PostgreSQL 临时表实际提交发布和回滚事务后核对完整配置。正式写入使用行锁和整行原值校验，写后结果与演练一致。配置快照、回滚 SQL 和验收记录位于 `/opt/goodhr-release/windows-6.3.6.2-fddd696a-20261230/`。
- 发布前后根盘可用约 4.5 GiB，`/www` 与 Docker 共用分区可用约 6.6 GiB。服务器运行容器 16 个，不同镜像 89 个。生产前后端容器与镜像未切换。
