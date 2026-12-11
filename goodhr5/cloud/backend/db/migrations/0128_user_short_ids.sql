-- 文件作用说明：为免邮箱账号分配可分享的固定短 ID，保留原用户主键和邮箱关联。
CREATE TABLE IF NOT EXISTS user_short_ids (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    short_id TEXT NOT NULL UNIQUE CHECK (short_id ~ '^GH-[A-Z0-9]{8}$')
);
COMMENT ON TABLE user_short_ids IS '供免邮箱账号展示和接受团队邀请的公开短 ID';
COMMENT ON COLUMN user_short_ids.user_id IS '短 ID 所属用户的原主键';
COMMENT ON COLUMN user_short_ids.short_id IS '短 ID，分配后固定，仅用于查找邀请对象';

-- 唯一约束处理并发和随机碰撞，分配过程不改用户及历史记录。
CREATE OR REPLACE FUNCTION assign_user_short_id(target_user_id UUID)
RETURNS VOID LANGUAGE plpgsql AS $$
BEGIN
    LOOP
        INSERT INTO user_short_ids (user_id, short_id)
        VALUES (target_user_id, 'GH-' || translate(upper(encode(gen_random_bytes(6), 'base64')), '+/', '89'))
        ON CONFLICT DO NOTHING;
        EXIT WHEN FOUND OR EXISTS (SELECT 1 FROM user_short_ids WHERE user_id = target_user_id);
    END LOOP;
END;
$$;

-- 新建账号和旧客户端继续写入原用户表，由数据库统一分配。
CREATE OR REPLACE FUNCTION assign_wechat_user_short_id()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    PERFORM assign_user_short_id(NEW.id);
    RETURN NEW;
END;
$$;

CREATE OR REPLACE TRIGGER users_assign_wechat_short_id
    AFTER INSERT ON users
    FOR EACH ROW WHEN (lower(NEW.email) LIKE '%@wechat.goodhr.invalid')
    EXECUTE FUNCTION assign_wechat_user_short_id();

-- 补齐已注册的免邮箱账号。
SELECT assign_user_short_id(u.id)
FROM users u
WHERE lower(u.email) LIKE '%@wechat.goodhr.invalid'
  AND NOT EXISTS (SELECT 1 FROM user_short_ids short WHERE short.user_id = u.id);
