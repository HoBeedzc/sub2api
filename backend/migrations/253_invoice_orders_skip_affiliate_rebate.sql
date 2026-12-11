-- 开票订单不产生邀请返利，并支持管理员在返利记录里手动取消返利。

-- 1) 订单的开票标记：用户下单时勾选「需要开票」。
-- 历史订单的开票意愿当时只体现在 fee_rate 里，无法可靠反推，保持 false，不做回填。
ALTER TABLE payment_orders
    ADD COLUMN IF NOT EXISTS invoice_requested BOOLEAN NOT NULL DEFAULT false;

COMMENT ON COLUMN payment_orders.invoice_requested IS '用户下单时是否勾选开票；开票订单不产生邀请返利';

-- 2) 返利入账流水的取消标记：revoked_at 非空表示该笔返利已被管理员取消，
-- 不再计入单人返利上限、被邀请人累计返利与邀请人历史返利。
ALTER TABLE user_affiliate_ledger
    ADD COLUMN IF NOT EXISTS revoked_at TIMESTAMPTZ NULL;

ALTER TABLE user_affiliate_ledger
    ADD COLUMN IF NOT EXISTS revoked_by BIGINT NULL;

ALTER TABLE user_affiliate_ledger
    ADD COLUMN IF NOT EXISTS revoke_reason VARCHAR(200) NULL;

COMMENT ON COLUMN user_affiliate_ledger.revoked_at IS '返利被管理员取消的时间；NULL 表示有效';
COMMENT ON COLUMN user_affiliate_ledger.revoked_by IS '取消该笔返利的管理员用户 ID';
COMMENT ON COLUMN user_affiliate_ledger.revoke_reason IS '管理员填写的取消原因';
