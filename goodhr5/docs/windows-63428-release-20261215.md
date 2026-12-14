<!-- 文件作用说明：记录 Windows 6.3.4.28 的发布来源、选岗验证、已知问题和配置恢复位置。 -->

# Windows 6.3.4.28 发布记录

2026 年 12 月 15 日，Windows x64 本地程序从 6.3.4.27 升至 6.3.4.28，与线上 Mac 版本一致。使用前端升级判断函数确认此次为可选更新。

## 猎聘选岗验证

本次修复猎聘猎头端开聊选岗时列表提前停止滚动、找不到首行岗位的问题。用打包后的 Worker 和 Windows Camoufox 在独立测试页运行真实滚轮操作。省略标题匹配和回到首行选岗均通过，已单独复测两项选岗及其选中回显。验证使用本机测试页，未操作招聘账号。

**已知问题**　完整浏览器测试 `TestGreetingJobIsolatedBrowser` 两次在后续的重复标签恢复步骤失败。关闭全部同地址标签后，Camoufox 创建新页面时返回 `window is null`。使用 6.3.4.27 的原测试和原 Worker 也复现了相同错误。本轮按主分支源码发布，该问题仍存在。

## 构建与下载

- 主分支提交为 `97636a01ddefa58f46f08bd7df8a9f296e55168f`。执行 `package-tools/package-windows.bat 6.3.4.28 build`，成品为生产环境，源码提交一致，`vcs.modified=false`。
- Windows 主程序在隔离数据目录启动，健康检查返回 6.3.4.28。默认 Go 测试和 vet 通过。Worker 测试 404 项通过、2 项跳过。Mac arm64 和 amd64 交叉编译通过，未做 Mac 真机验证。
- ZIP 大小为 31,696,108 字节，SHA-256 为 `0bd53e8cc45875cee2270eba1504343783631ff7f3afaf97121381f97f738139`。公网完整下载 HTTP 200，大小、摘要和 CRC 校验通过。[Windows ZIP](https://oss2.58it.cn/goodhr-local-agent-v6.3.4.28-windows-x64-0bd53e8c.zip)
- 实际更新器校验并解压 ZIP，通过安装器摘要和安装教程图片检查。安装器 SHA-256 为 `ebb2db112e7304a657a476a25be11d25ed3f7ad389144dc7572934c21509ffbd`。本轮未执行覆盖安装。

## 发布与恢复

- 更新记录从 31 条增加到 32 条。原有 31 条公开记录逐项一致。更新接口和官网下载页均返回 HTTP 200，Windows 指向本次 ZIP，Mac 指向 6.3.4.28 PKG。[更新接口](https://goodhr.58it.cn/api/system/local-agent-updates) · [官网下载页](https://goodhr.58it.cn/download)
- 服务器配置快照和回滚 SQL 存放于 `/opt/goodhr-release/windows-6.3.4.28-97636a01-20261215/`。临时表发布、回滚和原值比对通过。
- 发布前后根盘可用约 1.6 GiB，`/www` 可用约 2.8 GiB。前端容器 `304b5de04914` 使用镜像 `b6afe92fc80b`，后端容器 `157011d9263a` 使用镜像 `16dcf3524cc8`。本轮仅发布 Windows 分发包及更新配置。
