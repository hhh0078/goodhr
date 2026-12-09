<!-- 记录 Windows 6.3.4.26 的构建来源、分发包摘要、线上验收和配置回滚位置。 -->

# Windows 6.3.4.26 发布记录

2026 年 12 月 9 日，Windows x64 本地程序从 6.3.4.18 更新到 6.3.4.26，与线上 Mac 版本一致。本次为可选更新，包含猎聘开聊时的岗位匹配和下拉框滚动判断修复，以及 BOSS 聊天记录读取改进。

## 构建与下载

- 构建来源为主分支提交 `705c38598935a5fc589531b7d06367c99906b111`。使用专用工具 `package-tools/package-windows.bat 6.3.4.26 build`，产物记录为生产环境，`vcs.modified=false`。
- Windows 用户下载 ZIP，内含安装器和安装教程图片。公开文件大小为 31,690,986 字节，SHA-256 为 `7ea580e559f773458eb9210504d4d936e7ea7fe4ef20095948bc0b3cdf5be2ed`。[下载 Windows ZIP](https://oss2.58it.cn/goodhr-local-agent-v6.3.4.26-windows-x64-7ea580e5.zip)
- 完整公网下载返回 HTTP 200，文件大小、摘要及 ZIP 条目 CRC 校验通过。正式更新器的校验与解压流程通过，所得安装器 SHA-256 为 `0cd9b2e7c393f51e7ccb871d53a85609305015176e23ed706e9fc6028fb79fe7`。

## 验收范围

- Windows x64 程序使用隔离数据目录启动，端口 51484 健康检查返回 6.3.4.26。Go 测试与 `go vet` 通过。Mac 的 arm64 和 amd64 交叉编译通过。本轮未做 Mac 真机安装或招聘账号实测。
- Worker 首轮有一项临时下载目录重命名测试遇到文件占用。该项单独复测五次均通过，随后整套复测 404 项通过，2 项跳过，0 项失败。

## 线上配置与恢复

- 线上更新记录由 27 条增至 28 条，新增 Windows 条目置顶。数据库核对通过，原有 Mac 条目、历史顺序及升级策略均保留。更新接口已返回本版 Windows ZIP、匹配的摘要和原 Mac 6.3.4.26 PKG，官网下载页返回 HTTP 200 并指向新版 ZIP。[更新接口](https://goodhr.58it.cn/api/system/local-agent-updates) · [官网下载页](https://goodhr.58it.cn/download)
- 更新配置快照、精确回滚 SQL 和回滚演练结果保存在服务器 `/opt/goodhr-release/windows-6.3.4.26-705c3859-20261209/`。本轮回滚演练通过。
- 发布只涉及 Windows 分发包和更新配置。线上前、后端仍由容器 `81885590bb9c` 和 `9da3039593f3` 提供服务。本轮未构建或切换云端镜像。发布前后根盘可用约 4.0 GiB，`/www` 可用约 2.4 GiB。
