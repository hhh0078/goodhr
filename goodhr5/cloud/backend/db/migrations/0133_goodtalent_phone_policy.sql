-- 本迁移为新迁移批次冻结手机号冲突策略，并保存覆盖前版本；已有批次继续人工处理，不修改任何业务简历。
ALTER TABLE goodtalent_batches ADD COLUMN IF NOT EXISTS candidate_phone_conflict_policy TEXT NOT NULL DEFAULT 'manual'
 CHECK(candidate_phone_conflict_policy IN ('manual','overwrite','skip'));
COMMENT ON COLUMN goodtalent_batches.candidate_phone_conflict_policy IS '本批冻结的手机号重复策略：旧端manual人工确认、overwrite覆盖、skip跳过复用';
ALTER TABLE goodtalent_items ADD COLUMN IF NOT EXISTS phone_target_id TEXT NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS overwrite_before JSONB;
COMMENT ON COLUMN goodtalent_items.phone_target_id IS '预检确认双方唯一精确手机号对应的目标简历，执行前重新核对，不作为任意复用授权';
COMMENT ON COLUMN goodtalent_items.overwrite_before IS '同事务保存覆盖前的简历及来源映射，用于撤回恢复；只保存在已授权团队的私有账本';

ALTER TABLE goodtalent_items ADD COLUMN IF NOT EXISTS committed_at TIMESTAMPTZ;
COMMENT ON COLUMN goodtalent_items.committed_at IS '本条实际业务写入或复用的时间；覆盖撤回只保护此后其他批次的使用，旧记录保持空';

-- 回退到旧程序时，旧撤回逻辑不认识覆盖版本；数据库必须阻止它把未恢复的覆盖项当作暂存项丢弃。
CREATE OR REPLACE FUNCTION goodtalent_guard_overwrite_restore() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.overwrite_before IS NOT NULL AND OLD.state='overwritten' AND NEW.state='rolled_back' THEN
  RAISE EXCEPTION 'overwrite requires version restoration before rollback' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
COMMENT ON FUNCTION goodtalent_guard_overwrite_restore() IS '保护未恢复的覆盖版本不被旧接收程序按普通暂存项丢弃';
DO $$ BEGIN
 IF NOT EXISTS(SELECT 1 FROM pg_trigger WHERE tgname='goodtalent_guard_overwrite_restore' AND tgrelid='goodtalent_items'::regclass) THEN
  CREATE TRIGGER goodtalent_guard_overwrite_restore BEFORE UPDATE OF state ON goodtalent_items FOR EACH ROW EXECUTE FUNCTION goodtalent_guard_overwrite_restore();
 END IF;
END $$;
