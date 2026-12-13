-- 文件作用：允许时间套餐写入原微信退款记录，同一订单只允许一次未撤销的剩余整天退款。
ALTER TABLE payment_refunds DROP CONSTRAINT payment_refunds_refund_type_check,
    ADD CONSTRAINT payment_refunds_refund_type_check CHECK (refund_type IN ('membership','ai_balance','ai_time'));
COMMENT ON COLUMN payment_refunds.refund_type IS '退款类型：旧会员、AI按量余额或时间套餐';
COMMENT ON COLUMN payment_refunds.deducted_days IS '退款预扣的会员天数或时间套餐剩余整天数';
COMMENT ON COLUMN payment_refunds.rights_reserved IS '已预扣按量本金及赠送或时间套餐天数，仅明确失败时允许原子返还';
CREATE UNIQUE INDEX idx_time_refund_order_reserved ON payment_refunds(order_no)
    WHERE refund_type='ai_time' AND status NOT IN ('failed','closed');
COMMENT ON INDEX idx_time_refund_order_reserved IS '同一时间套餐订单只退一次剩余整天，明确失败后可重试';
