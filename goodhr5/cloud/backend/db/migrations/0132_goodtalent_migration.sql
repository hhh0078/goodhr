-- 本迁移为GoodTalent团队迁移增加授权、暂存、幂等和精确撤回账本；复用岗位、客户、简历及推荐主体，保留旧客户岗位和绑定。
ALTER TABLE positions ADD COLUMN IF NOT EXISTS customer_id TEXT REFERENCES headhunter_customers(id),
 ADD COLUMN IF NOT EXISTS business_config JSONB NOT NULL DEFAULT '{}',
 ADD COLUMN IF NOT EXISTS automation_configured BOOLEAN NOT NULL DEFAULT true;
COMMENT ON COLUMN positions.customer_id IS '直接关联的同团队客户；普通岗位允许为空，写入和成员迁移必须重新检查团队';
COMMENT ON COLUMN positions.business_config IS '岗位城市、部门、年薪万元、人数、学历经验、职责要求、业务状态和来源快照';
COMMENT ON COLUMN positions.automation_configured IS '自动招聘是否已明确配置；迁入纯业务岗位为false，不得默认平台或启动任务';
ALTER TABLE candidate_recommendations ADD COLUMN IF NOT EXISTS source_stage_label TEXT NOT NULL DEFAULT '';
ALTER TABLE candidate_recommendation_events ADD COLUMN IF NOT EXISTS source_stage_label TEXT NOT NULL DEFAULT '', ADD COLUMN IF NOT EXISTS source_order INTEGER;
COMMENT ON COLUMN candidate_recommendation_events.source_order IS '来源推荐历史原数组顺序，零开始，普通事件为空';
COMMENT ON COLUMN candidate_recommendations.source_stage_label IS '导入时的原推进节点名称；常规阶段为空';
COMMENT ON COLUMN candidate_recommendation_events.source_stage_label IS '历史事件的原推进节点名称快照';

CREATE TABLE IF NOT EXISTS goodtalent_batches (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(), integration_id TEXT NOT NULL, source_instance TEXT NOT NULL,
 source_tenant TEXT NOT NULL, source_actor TEXT NOT NULL, target_tenant UUID NOT NULL REFERENCES tenants(id),
 target_user UUID NOT NULL REFERENCES users(id), target_email TEXT NOT NULL, snapshot_id TEXT NOT NULL,
 snapshot_hash TEXT NOT NULL, manifest JSONB NOT NULL, source_admin JSONB NOT NULL,
 status TEXT NOT NULL DEFAULT 'awaiting_approval', approved_by UUID REFERENCES users(id), approved_at TIMESTAMPTZ,
 lease_until TIMESTAMPTZ, error_code TEXT NOT NULL DEFAULT '', error_message TEXT NOT NULL DEFAULT '',
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 UNIQUE(integration_id,source_instance,source_tenant,snapshot_id,target_tenant)
);
COMMENT ON TABLE goodtalent_batches IS 'GoodTalent一次冻结快照的接收授权、后台进度与撤回状态';
COMMENT ON COLUMN goodtalent_batches.id IS '目标批次编号';
COMMENT ON COLUMN goodtalent_batches.integration_id IS '服务端配置的集成凭证编号';
COMMENT ON COLUMN goodtalent_batches.source_instance IS '已签名的源部署唯一标识';
COMMENT ON COLUMN goodtalent_batches.source_tenant IS '源团队编号字符串';
COMMENT ON COLUMN goodtalent_batches.source_actor IS '源端当前发起管理员编号';
COMMENT ON COLUMN goodtalent_batches.target_tenant IS '批准接收的唯一目标团队';
COMMENT ON COLUMN goodtalent_batches.target_user IS '接收邮箱对应的现有账号';
COMMENT ON COLUMN goodtalent_batches.target_email IS '本批冻结的接收邮箱';
COMMENT ON COLUMN goodtalent_batches.snapshot_id IS '源端冻结快照编号';
COMMENT ON COLUMN goodtalent_batches.snapshot_hash IS '原始清单JSON字节的SHA256';
COMMENT ON COLUMN goodtalent_batches.manifest IS '冻结的分类计数、分片摘要及附件摘要清单';
COMMENT ON COLUMN goodtalent_batches.source_admin IS '受集成签名保护的源管理员与新鲜邮箱验证证明';
COMMENT ON COLUMN goodtalent_batches.status IS '授权、上传、校验、导入、部分失败和撤回状态';
COMMENT ON COLUMN goodtalent_batches.approved_by IS '实际授权接收的目标团队管理员';
COMMENT ON COLUMN goodtalent_batches.approved_at IS '目标授权发生时间';
COMMENT ON COLUMN goodtalent_batches.lease_until IS '后台执行租约，崩溃后可恢复';
COMMENT ON COLUMN goodtalent_batches.error_code IS '最近一次稳定错误码';
COMMENT ON COLUMN goodtalent_batches.error_message IS '不含简历原文的失败说明';
COMMENT ON COLUMN goodtalent_batches.created_at IS '本批首次创建时间';
COMMENT ON COLUMN goodtalent_batches.updated_at IS '最后进度更新时间';

CREATE TABLE IF NOT EXISTS goodtalent_nonces (integration_id TEXT NOT NULL, nonce TEXT NOT NULL, used_at TIMESTAMPTZ NOT NULL DEFAULT now(), PRIMARY KEY(integration_id,nonce));
COMMENT ON TABLE goodtalent_nonces IS '集成请求防重放记录，仅保留有效时间窗口';
COMMENT ON COLUMN goodtalent_nonces.integration_id IS '集成凭证编号';
COMMENT ON COLUMN goodtalent_nonces.nonce IS '每次请求独立的随机数';
COMMENT ON COLUMN goodtalent_nonces.used_at IS '服务器首次接受时间';
CREATE TABLE IF NOT EXISTS goodtalent_email_proofs (integration_id TEXT NOT NULL, verification_id TEXT NOT NULL, batch_id UUID NOT NULL REFERENCES goodtalent_batches(id), PRIMARY KEY(integration_id,verification_id));
COMMENT ON TABLE goodtalent_email_proofs IS '同邮箱快捷授权的一次性源端验证码消费证明';
COMMENT ON COLUMN goodtalent_email_proofs.integration_id IS '集成凭证编号';
COMMENT ON COLUMN goodtalent_email_proofs.verification_id IS '源端当前迁移用途的唯一验证编号';
COMMENT ON COLUMN goodtalent_email_proofs.batch_id IS '证明唯一绑定的接收批次';

CREATE TABLE IF NOT EXISTS goodtalent_chunks (batch_id UUID NOT NULL REFERENCES goodtalent_batches(id), seq INTEGER NOT NULL CHECK(seq>0), digest TEXT NOT NULL, record_count INTEGER NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now(), PRIMARY KEY(batch_id,seq));
COMMENT ON TABLE goodtalent_chunks IS '已校验并持久接收的不可变上传分片';
COMMENT ON COLUMN goodtalent_chunks.batch_id IS '所属批次';
COMMENT ON COLUMN goodtalent_chunks.seq IS '从1开始的稳定分片序号';
COMMENT ON COLUMN goodtalent_chunks.digest IS '原始records数组的SHA256';
COMMENT ON COLUMN goodtalent_chunks.record_count IS '本分片记录数量';
COMMENT ON COLUMN goodtalent_chunks.created_at IS '首次接受时间';

CREATE TABLE IF NOT EXISTS goodtalent_items (
 batch_id UUID NOT NULL REFERENCES goodtalent_batches(id), entity_type TEXT NOT NULL, source_id TEXT NOT NULL,
 seq INTEGER NOT NULL, source_revision TEXT NOT NULL, digest TEXT NOT NULL, payload JSONB NOT NULL,
 state TEXT NOT NULL DEFAULT 'staged', target_table TEXT NOT NULL DEFAULT '', target_id TEXT NOT NULL DEFAULT '',
 created_here BOOLEAN NOT NULL DEFAULT false, rollback_deleted BOOLEAN NOT NULL DEFAULT false, target_fingerprint TEXT NOT NULL DEFAULT '',
 resolution_id TEXT NOT NULL DEFAULT '', conflict_targets JSONB NOT NULL DEFAULT '[]', error_code TEXT NOT NULL DEFAULT '', error_message TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(batch_id,entity_type,source_id)
);
COMMENT ON TABLE goodtalent_items IS '不可变来源记录和逐项写入账本；只有created_here可作为撤回新增证明';
COMMENT ON COLUMN goodtalent_items.batch_id IS '所属冻结批次';
COMMENT ON COLUMN goodtalent_items.entity_type IS '协议限定的来源实体类型';
COMMENT ON COLUMN goodtalent_items.source_id IS '来源稳定编号或历史事件复合编号';
COMMENT ON COLUMN goodtalent_items.seq IS '来源上传分片序号';
COMMENT ON COLUMN goodtalent_items.source_revision IS '源记录快照版本';
COMMENT ON COLUMN goodtalent_items.digest IS '原始payload字节摘要';
COMMENT ON COLUMN goodtalent_items.payload IS '经签名和摘要核实的完整原始字段，不存账号密钥';
COMMENT ON COLUMN goodtalent_items.state IS '暂存、冲突、新增、复用、失败、撤回或保护保留';
COMMENT ON COLUMN goodtalent_items.target_table IS '后端白名单内的真实目标表';
COMMENT ON COLUMN goodtalent_items.target_id IS '真实目标记录编号';
COMMENT ON COLUMN goodtalent_items.created_here IS '真实业务写入与本账本在同一事务新增的标记';
COMMENT ON COLUMN goodtalent_items.rollback_deleted IS '撤回事务实际删除过目标业务行，不把暂存丢弃或复用计为删除';
COMMENT ON COLUMN goodtalent_items.target_fingerprint IS '写入后的目标行摘要，撤回前核对后续修改';
COMMENT ON COLUMN goodtalent_items.resolution_id IS '接收管理员明确确认复用的已有目标编号';
COMMENT ON COLUMN goodtalent_items.conflict_targets IS '仅当前目标团队内可供明确复用的重复目标编号';
COMMENT ON COLUMN goodtalent_items.error_code IS '可定位到本来源记录的错误码';
COMMENT ON COLUMN goodtalent_items.error_message IS '不含完整简历的错误说明';
CREATE INDEX IF NOT EXISTS goodtalent_items_target ON goodtalent_items(target_table,target_id);

CREATE TABLE IF NOT EXISTS goodtalent_mappings (
 integration_id TEXT NOT NULL, source_instance TEXT NOT NULL, source_tenant TEXT NOT NULL, target_tenant UUID NOT NULL REFERENCES tenants(id),
 entity_type TEXT NOT NULL, source_id TEXT NOT NULL, target_table TEXT NOT NULL, target_id TEXT NOT NULL,
 digest TEXT NOT NULL, created_batch UUID NOT NULL REFERENCES goodtalent_batches(id), active BOOLEAN NOT NULL DEFAULT true,
 PRIMARY KEY(integration_id,source_instance,source_tenant,target_tenant,entity_type,source_id)
);
COMMENT ON TABLE goodtalent_mappings IS '跨批次稳定来源映射，不用姓名模糊合并，不覆盖已有业务';
COMMENT ON COLUMN goodtalent_mappings.integration_id IS '集成凭证编号';
COMMENT ON COLUMN goodtalent_mappings.source_instance IS '源部署标识';
COMMENT ON COLUMN goodtalent_mappings.source_tenant IS '源团队编号';
COMMENT ON COLUMN goodtalent_mappings.target_tenant IS '目标团队编号';
COMMENT ON COLUMN goodtalent_mappings.entity_type IS '来源实体类型';
COMMENT ON COLUMN goodtalent_mappings.source_id IS '来源稳定编号';
COMMENT ON COLUMN goodtalent_mappings.target_table IS '目标白名单表';
COMMENT ON COLUMN goodtalent_mappings.target_id IS '目标记录编号';
COMMENT ON COLUMN goodtalent_mappings.digest IS '已确认来源内容摘要，变化须明确处理';
COMMENT ON COLUMN goodtalent_mappings.created_batch IS '首次建立当前映射的批次';
COMMENT ON COLUMN goodtalent_mappings.active IS '目标仍存在，完整撤回后失效但保留审计';

CREATE TABLE IF NOT EXISTS goodtalent_files (batch_id UUID NOT NULL REFERENCES goodtalent_batches(id), source_id TEXT NOT NULL, digest TEXT NOT NULL, size_bytes BIGINT NOT NULL CHECK(size_bytes>0), file_name TEXT NOT NULL DEFAULT '', content_type TEXT NOT NULL DEFAULT 'application/octet-stream', verified BOOLEAN NOT NULL DEFAULT false, removed BOOLEAN NOT NULL DEFAULT false, PRIMARY KEY(batch_id,source_id));
COMMENT ON TABLE goodtalent_files IS '私有迁移附件，存储路径仅由批次和摘要生成，不接收任意磁盘路径';
COMMENT ON COLUMN goodtalent_files.batch_id IS '授权批次';
COMMENT ON COLUMN goodtalent_files.source_id IS '来源文件编号';
COMMENT ON COLUMN goodtalent_files.digest IS '实际二进制SHA256';
COMMENT ON COLUMN goodtalent_files.size_bytes IS '预检声明并实际复核的文件字节数';
COMMENT ON COLUMN goodtalent_files.file_name IS '仅用于显示的原文件名';
COMMENT ON COLUMN goodtalent_files.content_type IS '用于安全下载的文件类型';
COMMENT ON COLUMN goodtalent_files.verified IS '实际文件已完整写入并核实摘要';
COMMENT ON COLUMN goodtalent_files.removed IS '本批完整撤回且已无业务引用';

CREATE TABLE IF NOT EXISTS headhunter_projects (id UUID PRIMARY KEY DEFAULT gen_random_uuid(), tenant_id UUID NOT NULL REFERENCES tenants(id), owner_email TEXT NOT NULL, payload JSONB NOT NULL DEFAULT '{}', created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
COMMENT ON TABLE headhunter_projects IS '独立项目资料库，不强加不存在的客户或岗位关系';
COMMENT ON COLUMN headhunter_projects.id IS '独立项目编号';
COMMENT ON COLUMN headhunter_projects.tenant_id IS '所属团队';
COMMENT ON COLUMN headhunter_projects.owner_email IS '当前有效负责人';
COMMENT ON COLUMN headhunter_projects.payload IS '名称、概述、联系方式、材料和原始备注';
COMMENT ON COLUMN headhunter_projects.created_at IS '目标创建时间';
COMMENT ON COLUMN headhunter_projects.updated_at IS '最后编辑时间';

CREATE TABLE IF NOT EXISTS goodtalent_business_notes (id UUID PRIMARY KEY DEFAULT gen_random_uuid(), tenant_id UUID NOT NULL REFERENCES tenants(id), entity_type TEXT NOT NULL, entity_id TEXT NOT NULL, content TEXT NOT NULL, author_name TEXT NOT NULL DEFAULT '', author_email TEXT NOT NULL DEFAULT '', occurred_at TIMESTAMPTZ NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now());
COMMENT ON TABLE goodtalent_business_notes IS '客户、岗位及独立项目的导入历史备注，候选人仍复用candidate_notes';
COMMENT ON COLUMN goodtalent_business_notes.id IS '备注编号';
COMMENT ON COLUMN goodtalent_business_notes.tenant_id IS '所属团队';
COMMENT ON COLUMN goodtalent_business_notes.entity_type IS '客户、岗位或项目类型';
COMMENT ON COLUMN goodtalent_business_notes.entity_id IS '统一目标业务编号';
COMMENT ON COLUMN goodtalent_business_notes.content IS '完整历史正文，不按普通输入框限制截断';
COMMENT ON COLUMN goodtalent_business_notes.author_name IS '原作者姓名快照';
COMMENT ON COLUMN goodtalent_business_notes.author_email IS '原作者邮箱快照，不代表登录授权';
COMMENT ON COLUMN goodtalent_business_notes.occurred_at IS '实际发生时间';
COMMENT ON COLUMN goodtalent_business_notes.created_at IS '目标入库时间';

CREATE TABLE IF NOT EXISTS goodtalent_documents (id UUID PRIMARY KEY DEFAULT gen_random_uuid(), tenant_id UUID NOT NULL REFERENCES tenants(id), recommendation_id UUID NOT NULL REFERENCES candidate_recommendations(id), batch_id UUID NOT NULL, file_source_id TEXT NOT NULL, payload JSONB NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now(), FOREIGN KEY(batch_id,file_source_id) REFERENCES goodtalent_files(batch_id,source_id));
COMMENT ON TABLE goodtalent_documents IS '与现有推荐记录关联的推荐稿成品及生成快照，不复制在线编辑器凭证';
COMMENT ON COLUMN goodtalent_documents.id IS '目标推荐稿编号';
COMMENT ON COLUMN goodtalent_documents.tenant_id IS '目标团队';
COMMENT ON COLUMN goodtalent_documents.recommendation_id IS '既有推荐主体编号';
COMMENT ON COLUMN goodtalent_documents.batch_id IS '文件所属迁移批次';
COMMENT ON COLUMN goodtalent_documents.file_source_id IS '已验证的来源文件编号';
COMMENT ON COLUMN goodtalent_documents.payload IS '原名称、版本、状态、模板来源和生成快照';
COMMENT ON COLUMN goodtalent_documents.created_at IS '目标创建时间';

CREATE TABLE IF NOT EXISTS goodtalent_file_links (id UUID PRIMARY KEY DEFAULT gen_random_uuid(), tenant_id UUID NOT NULL REFERENCES tenants(id), batch_id UUID NOT NULL, file_source_id TEXT, entity_type TEXT NOT NULL, entity_id TEXT NOT NULL, usage TEXT NOT NULL DEFAULT '', payload JSONB NOT NULL DEFAULT '{}', FOREIGN KEY(batch_id,file_source_id) REFERENCES goodtalent_files(batch_id,source_id));
COMMENT ON TABLE goodtalent_file_links IS '经目标业务权限核对的私有文件引用；共享文件按真实引用保护';
COMMENT ON COLUMN goodtalent_file_links.id IS '文件引用编号';
COMMENT ON COLUMN goodtalent_file_links.tenant_id IS '目标团队';
COMMENT ON COLUMN goodtalent_file_links.batch_id IS '实际文件的所属批次';
COMMENT ON COLUMN goodtalent_file_links.file_source_id IS '该批次已验证的来源文件编号';
COMMENT ON COLUMN goodtalent_file_links.entity_type IS '目标候选人、客户、统一岗位、独立项目或推荐稿';
COMMENT ON COLUMN goodtalent_file_links.entity_id IS '已核实团队的目标业务编号';
COMMENT ON COLUMN goodtalent_file_links.usage IS '简历、头像、材料或推荐稿用途';
COMMENT ON COLUMN goodtalent_file_links.payload IS '原文件引用信息及明确的外链说明';

-- 防止新增、编辑或更换岗位负责人时引用其他团队客户。
CREATE OR REPLACE FUNCTION goodtalent_check_position_customer() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT NEW.automation_configured AND NEW.status='running' THEN RAISE EXCEPTION '业务岗位尚未配置招聘平台和账号'; END IF;
 IF NEW.customer_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM headhunter_customers c JOIN users u ON u.id=NEW.user_id WHERE c.id=NEW.customer_id AND c.tenant_id=u.tenant_id) THEN
  RAISE EXCEPTION '岗位客户必须属于相同团队';
 END IF;
 RETURN NEW;
END;
$$;
DO $gt_trigger$ BEGIN IF NOT EXISTS(SELECT 1 FROM pg_trigger WHERE tgname='goodtalent_position_customer_guard' AND tgrelid='positions'::regclass) THEN CREATE TRIGGER goodtalent_position_customer_guard BEFORE INSERT OR UPDATE OF customer_id,user_id,automation_configured,status ON positions FOR EACH ROW EXECUTE FUNCTION goodtalent_check_position_customer(); END IF; END; $gt_trigger$;
COMMENT ON FUNCTION goodtalent_check_position_customer() IS '新增或换负责人时校验岗位和客户的团队一致';
-- 成员转团队前须先处理名下已关联客户的岗位，禁止无声带走原团队业务资料。
CREATE OR REPLACE FUNCTION goodtalent_check_owner_team() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.tenant_id IS DISTINCT FROM OLD.tenant_id AND EXISTS(SELECT 1 FROM positions p JOIN headhunter_customers c ON c.id=p.customer_id WHERE p.user_id=NEW.id AND c.tenant_id IS DISTINCT FROM NEW.tenant_id) THEN
  RAISE EXCEPTION '成员转团队前请先处理其关联客户岗位';
 END IF;
 RETURN NEW;
END;
$$;
DO $gt_trigger$ BEGIN IF NOT EXISTS(SELECT 1 FROM pg_trigger WHERE tgname='goodtalent_owner_team_guard' AND tgrelid='users'::regclass) THEN CREATE TRIGGER goodtalent_owner_team_guard BEFORE UPDATE OF tenant_id ON users FOR EACH ROW EXECUTE FUNCTION goodtalent_check_owner_team(); END IF; END; $gt_trigger$;
COMMENT ON FUNCTION goodtalent_check_owner_team() IS '保护成员转团队时名下岗位的既有客户关系';

-- 团队标签保留原颜色和显示顺序，不变为任何成员的个人收藏。
ALTER TABLE candidate_tags ADD COLUMN IF NOT EXISTS color TEXT NOT NULL DEFAULT '', ADD COLUMN IF NOT EXISTS sort_order INTEGER NOT NULL DEFAULT 0;
COMMENT ON COLUMN candidate_tags.color IS '迁入团队标签的原颜色，仅用于标签展示';
COMMENT ON COLUMN candidate_tags.sort_order IS '标签的原始显示顺序，旧标签默认为零';

-- 依实体读取迁入材料、备注和跨批次来源时使用明确索引，避免扫描全量账本。
CREATE INDEX IF NOT EXISTS goodtalent_mappings_target ON goodtalent_mappings(target_tenant,entity_type,target_id) WHERE active;
CREATE INDEX IF NOT EXISTS goodtalent_file_links_entity ON goodtalent_file_links(tenant_id,entity_type,entity_id);
CREATE INDEX IF NOT EXISTS goodtalent_business_notes_entity ON goodtalent_business_notes(tenant_id,entity_type,entity_id);
CREATE INDEX IF NOT EXISTS headhunter_projects_list ON headhunter_projects(tenant_id,updated_at DESC,id);
