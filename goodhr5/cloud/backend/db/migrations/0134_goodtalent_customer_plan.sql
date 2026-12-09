-- 本迁移只保存客户冲突的明确新建和合并计划；原快照、真实旧批次与业务数据不变，实际新建仍等finalize。
ALTER TABLE goodtalent_items ADD COLUMN IF NOT EXISTS customer_plan JSONB NOT NULL DEFAULT '{}';
COMMENT ON COLUMN goodtalent_items.customer_plan IS '本批明确确认的客户新建名称编码或同批新建根来源编号；不改写冻结来源原文';
