<!-- 文件作用：记录GoodTalent迁移接收的联合协议、真实验证和正式启用方式，不包含密码或生产签名材料。 -->

# GoodTalent迁移接收

接收端复用positions、headhunter_customers、candidate_profiles、candidate_recommendations和candidate_recommendation_events。岗位直接关联同团队客户；旧headhunter_jobs及绑定保留。独立项目进入headhunter_projects，不虚构客户或岗位。来源成员只保存快照，不创建离职人员账号；未匹配负责人归批准接收的当前管理员。推荐节点保留原字典、名称和原顺序，迁入关闭岗位也保留历史。候选人月薪由元转K，岗位年薪仍为万元。

## 接口

路径前缀/api/integrations/goodtalent/v1。POST /batches创建冻结清单；POST /batches/{id}/approve使用目标当前管理员正常Bearer登录确认；POST /items、PUT /files/{source_file_id}、POST /validate、POST /resolutions、POST /finalize、GET批次、POST /rollback均位于批次路径下。网页登录还可读取批次和撤回，但不能冒充集成上传。浏览器从不接触HMAC密钥。

服务间仅使用X-GoodHR-Integration-Key-Id、X-GoodHR-Timestamp、X-GoodHR-Nonce、X-GoodHR-Content-SHA256、X-GoodHR-Signature五个头。签名内容为METHOD、原始RequestURI（含查询）、Unix秒、32位小写十六进制随机数、原始正文SHA256，以换行连接且结尾不加换行；HMAC-SHA256结果用标准Base64。有效窗口5分钟，每次重试使用新nonce。文件PUT为application/octet-stream，无需额外Bearer。

所有来源和引用ID都是字符串。manifest、records数组和payload分别验证原始JSON字节；不重新编码后验证摘要。分片从1连续编号，最多50条、正文2MiB；默认单文件20MiB。明确外链externalUrl只保留，内部关联fileId必须在本批清单并完整验证。服务不抓取来源URL。返回统一{ok:true,data:...}；错误为{ok:false,error:{code,message,details?}}。

同邮箱必须有当前迁移用途的新鲜一次性邮箱证明，且目标为唯一有效团队的管理员；没有证明或跨邮箱一律等待目标网页登录批准。账号、团队和批准人权限在每个写入事务重新核查，不根据客户端tenantId授权。

## 进度、重复项与撤回

状态包括awaiting_approval、uploading、needs_resolution、ready、importing、completed、partial_failed、rolling_back、rolled_back、rollback_conflict。counts按实体列expected/received/validated/created/reused/conflict/failed；last_accepted_seq、last_committed_seq及receipts支持恢复。created/reused也包含独立留档的成员和节点，不等于业务表新增行数。

来源映射跨批次限定集成、源部署、源团队和目标团队。重复项仅允许明确reuse；候选人还可明确keep_separate。同名客户须接收管理员先按已批准冻结资料预建目标，两条来源各自明确reuse同一target_id，岗位继续通过各自source_id关联。目标已有规模、作者、阶段等不覆盖。源同名客户预检会阻断，不通过故意写失败建立映射。

逐项业务写入、映射和新增账本在同一事务提交。撤回先锁批次并封住后续写入，逆依赖顺序逐项检查完整行摘要、真实外键及其他批次复用。后来编辑或引用的数据保留并报告；不使用会级联或写删除封印的普通简历清除接口。rollback.deleted只计算本次撤回事务确实删除的业务行；discarded_records是未落库、留档或复用来源的处置数。附件有存续业务引用时保留。预建客户为管理员明确创建的复用目标，撤回保留。

## 服务器配置及正式发布

环境变量仍支持GOODHR_GOODTALENT_ENABLED=true以及同前缀KEY_ID、SECRET、SOURCE_INSTANCE、FILES_DIR、PUBLIC_URL、MAX_FILE_MIB。ALLOW_LOCAL_HTTP仅用于本机隔离环境，生产禁止开启。

正式激活脚本保护既有Env和挂载，因此默认也可读/app/logs/.goodtalent/integration.json。配置为0600、父目录0700，附件在其files目录；这是现有持久logs挂载下的私有运行资料，不是日志缓存，禁止随日志或缓存删除，不放公开uploads。配置含enabled、key_id、secret、source_instance_id、public_url、files_dir、max_file_mib；缺失或不安全时集成写入关闭。关闭集成后，当前团队仍可授权读取既有资料、附件及执行安全撤回。配置启动时读取，变更后须按已核准的服务操作重启同一镜像。

scripts/goodtalent_receiver_setup.py的prepare只从既有唯一0600密钥文件读取，不生成第二把或输出密钥；account只创建指定命名的新测试邮箱及独立团队，随机强密码仅写0600文件；已有邮箱或输出文件直接拒绝。canonical仅从已批准上传快照给核对过的专用测试团队预建客户，正文不进入命令、聊天或输出，之后仍走正常预检和显式reuse。

正式发布仍由auto_deploy.sh编排deploy-build.sh --build-only、真实生产副本隔离与完整旧前后端回退验收、同不可变标签--activate-only。不得以本机测试代替正式镜像证据，不更改或绕过发布门禁。原始备份和证据保留，任务结束只清理本轮隔离容器及可重建构建目录。

## 验证范围

真实PostgreSQL17全量迁移后验证45条合成记录、四个真实格式文件、薪资、标签颜色/顺序、关闭岗位推荐历史、两来源复用同一客户、部分失败、后来编辑和新增引用保护、同邮箱证明、防重放与跨团队限制。测试命令：GOODHR_GOODTALENT_TEST_DSN=本机专用测试库 go test ./internal/httpapi -run '^TestGoodTalentPostgres'。

双边实际HTTP联调完成23条首批成功，第二批故意岗位写入失败，源端正常请求撤回。修正回执后真实删除1个新增客户、处置24条来源，原首批简历、客户、岗位、项目、推荐与附件保留。旧联调服务的标签颜色/顺序为空不冒充已验证；最新候选另有明确颜色及顺序断言。

前端类型检查、193项单测及生产构建通过；已查看1366px桌面及390px手机的批次、岗位表单、项目、客户、简历、推荐与企业招聘。以上均为本机合成验证，正式部署和真实630份简历迁移必须另记录实际版本、目的测试团队、附件哈希和抽样结果。
