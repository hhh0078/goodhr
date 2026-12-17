<!-- 文件作用说明：记录 Windows 6.3.6.1 的构建来源、版本判断、下载验收与配置恢复位置。 -->

# Windows 6.3.6.1 发布记录

2026 年 12 月 17 日，Windows x64 从 6.3.6 更新到 6.3.6.1，与线上 Mac 版本号一致。用控制台的版本判断函数和正式更新记录核对，6.3.6 用户可按需升级，6.3.5.1 用户须先更新才能启动岗位。

## 构建来源与测试范围

- 从 Gitee 主分支提交 `3663173db216d669bd511db9d91ff6867f628d08` 在独立工作目录执行 `package-tools/package-windows.bat 6.3.6.1 build`。核对正式服务地址、Windows x64 架构、提交号及 `vcs.modified=false`，以隔离数据目录启动成品，健康检查返回 `ok` 与 `6.3.6.1`。
- 登录后默认进入岗位管理由云端前端提供。本次打包复核了本地程序的关键词筛选、BOSS 本地文字识别和招呼额度处理。4 项专项测试通过，覆盖关键词模式不调用模型、排除词优先、识别组件异常及额度耗尽时停止点击等情况。测试使用模拟数据，未操作真实招聘账号。
- 本地程序 Go 默认测试及 `go vet ./...` 通过。Worker 测试通过 405 项，跳过 Mac 语言包与可选 Camoufox 扩展升级测试。Mac arm64 和 amd64 仅完成交叉编译，Mac 真机运行和 Vision 识别尚未验证。未重新打包 Mac。

## 下载与发布验收

- [Windows ZIP](https://oss2.58it.cn/goodhr-local-agent-v6.3.6.1-windows-x64-8208aba7.zip) 共 31,728,761 字节，SHA-256 为 `8208aba7068db1f1500572854dde6c717ab546b10f8763a9188ec4ec2b88273e`。本地核对 ZIP 的 CRC 和文件内容。实际更新器从公网下载完整 ZIP，校验并解压，安装器及教程图片与本地摘要一致。安装器 SHA-256 为 `dfbe4f713cbf05862438003d6a8948c34df3c1a9e44f5d40e3d46aff38a308e7`。未执行覆盖安装。
- [更新接口](https://goodhr.58it.cn/api/system/local-agent-updates)、[官网下载页](https://goodhr.58it.cn/download) 和 ZIP 均返回 HTTP 200。Windows 与 Mac 按钮均指向 6.3.6.1。新增 1 条 Windows 记录，原 40 条记录内容和顺序全部保留。
- 在 PostgreSQL 临时表执行发布和回滚事务后核对完整配置。正式写入使用行锁和整行原值校验，结果与演练一致。私有配置快照、回滚 SQL 与核对记录保存在 `/opt/goodhr-release/windows-6.3.6.1-3663173d-20261217/`。
- 发布前后根盘及 `/www` 与 Docker 共用分区各剩约 11 GiB。服务器运行容器 15 个，不同镜像 26 个，生产前后端容器与镜像未切换。
