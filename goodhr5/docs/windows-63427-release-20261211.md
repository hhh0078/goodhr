<!-- 文件作用说明：记录 Windows 6.3.4.27 的构建来源、线上下载与更新配置验收。 -->

# Windows 6.3.4.27 发布记录

2026 年 12 月 11 日，Windows 本地程序从 6.3.4.26 发布可选更新，与线上 Mac 6.3.4.27 对齐。本版取消设备绑定，保留同一账号的岗位启动检查，并完善猎聘选岗日志和重复标签页恢复。

## 打包与验证

- 主分支源码提交为 `81effbe2dde3bd2de13c649c891ed71f931cdf87`。使用项目专用入口 `package-tools/package-windows.bat 6.3.4.27 build` 打包。Windows 主程序记录了相同提交，`vcs.modified=false`。
- 公网 ZIP 共 31697591 字节，SHA-256 为 `4f6621995f06703e809a9362596629763ddfce779b5df16e55df41ed0f230c6a`。公开链接完整下载返回 HTTP 200，大小、摘要和 ZIP 条目 CRC 全部匹配。[下载 Windows ZIP](https://oss2.58it.cn/goodhr-local-agent-v6.3.4.27-windows-x64-4f662199.zip)
- ZIP 含安装器和教程图片。解压读取的安装器与本地产物 SHA-256 一致，为 `5eba2285bb8157893cb776e57e88d9e85787efa555115f31c0ff2c79ae53e5c4`。
- Go 全套测试和 vet 通过，Worker 测试 404 项通过、2 项跳过，macOS arm64 和 amd64 交叉编译通过。本轮未执行覆盖安装、真实招聘账号操作或 Mac 真机测试。独立 Windows 启动检查命令被本机执行策略拦截。

## 线上更新

- 更新接口从 29 条增至 30 条，首条 Windows 记录返回上述 ZIP 和摘要。此前 29 条公开记录逐项一致。官网下载页返回 HTTP 200，同时包含新版 Windows ZIP 和 Mac PKG。[官网](https://goodhr.58it.cn/download) · [更新接口](https://goodhr.58it.cn/api/system/local-agent-updates)
- 更新配置快照、精确回滚 SQL 和临时表回滚演练记录位于服务器 `/opt/goodhr-release/windows-6.3.4.27-81effbe2-20261211/`。本次回滚演练通过。
- 本轮只发布 Windows 文件和更新配置。发布前后前端、后端容器 ID 分别为 `2435d6ff7418`、`4c5ee2c214bc`。本轮未构建镜像或创建容器。根盘和 `/www` 的可用空间分别约 2.9 GiB、3.5 GiB。
