-- 文件作用：为自动回复单独保存各岗位的 AI 沟通偏好，历史岗位默认留空。
ALTER TABLE position_auto_reply_configs ADD COLUMN IF NOT EXISTS ai_note TEXT NOT NULL DEFAULT '';
COMMENT ON COLUMN position_auto_reply_configs.ai_note IS '仅供本岗位自动回复 AI 参考的称呼、语气和沟通优先顺序，不作为对外岗位事实';
