<!-- 文件作用说明：记录 Windows 6.3.5 的版本来源、修复范围、发布验收与配置恢复位置。 -->

# Windows 6.3.5 发布记录

2026 年 12 月 15 日，Windows x64 从 6.3.4.28 升级至 6.3.5，与已上线的 Mac 通用版一致。用控制台的版本判断函数和公网返回值核对过，6.3.4.28 用户须先升级再启动岗位，6.3.5 用户可正常通过版本检查。

## 两处修复

- 猎聘猎头端选岗由本地程序的 `internal/platform/hliepin/greet_job.go` 处理。测试覆盖 1、3、10 倍滚轮位移、列表重新打开时首行漏读、跳屏回顶重扫以及同名岗位拦截。在独立 Windows Camoufox 测试页用包内 Worker 实测省略标题匹配、回到第一行选岗和选中回显，均通过。未操作真实招聘账号。
- AI 服务商欠费重试由云端 `cloud/backend/internal/httpapi/ai_request.go` 处理。模拟上游返回结构化 `Arrearage`，分别验证主备切换后第 3 次恢复、连续失败共请求 4 次即停止。GoodHR 用户余额不足不触发这项重试。正式后端已运行对应提交，发布编号为 `auto-73d80c45def3-20261215T135704Z`。

完整浏览器用例 `TestGreetingJobIsolatedBrowser` 在上述选岗步骤之后的重复标签恢复环节失败。关闭全部同地址标签后，Camoufox 新建页面报 `window is null`，与 6.3.4.28 的已知问题一致。单独复测原用例中的两项选岗步骤通过。

## 构建与下载

- 源码为 `73d80c45def373d2baa988af43d637d08a9c8a60`。在独立工作目录以 UTF-8 控制台运行 `package-tools/package-windows.bat 6.3.5 build`，生产环境和提交号核验通过，`vcs.modified=false`。用隔离目录启动成品主程序，健康检查返回 6.3.5。
- 本地 Go 默认测试及 vet 通过。Worker 404 项通过，2 项跳过，分别为 Mac 语言包和可选的浏览器扩展升级测试。Mac arm64 和 amd64 仅完成交叉编译，未做 Mac 真机验证或重新打包。
- [Windows ZIP](https://oss2.58it.cn/goodhr-local-agent-v6.3.5-windows-x64-446a9858.zip) 为 31,707,339 字节，SHA-256 为 `446a98587fea7af56a492bc83016a617e25e84370b77b3b9e483ee6d2e5ea93f`。本机 ZIP 的 CRC 和两份文件内容核对通过。实际更新器已从公网完整下载并验证 ZIP 摘要、解压及安装教程图片。安装器 SHA-256 为 `287620a35c924491bd1de0ff58a124c8add6e93c28db770657f30e4e49a35893`。未执行覆盖安装。

## 上线与恢复

- [更新接口](https://goodhr.58it.cn/api/system/local-agent-updates) 与 [官网下载页](https://goodhr.58it.cn/download) 均返回 HTTP 200。两端的最新链接均为 6.3.5。新增一条 Windows 记录，原 34 条记录及顺序全部保留。
- 在 PostgreSQL 临时表执行发布和回滚后比对完整原值。正式配置写入使用行锁和整行原值校验，结果与演练完全一致。私有快照、回滚 SQL 和演练记录位于 `/opt/goodhr-release/windows-6.3.5-73d80c45-20261215/`。
- 根盘可用约 15 GiB，`/www` 与 Docker 共用分区可用空间从约 4.0 GiB 变为 3.9 GiB。发布前后均有 15 个运行容器、26 个不同镜像。前后端容器和镜像未切换。
