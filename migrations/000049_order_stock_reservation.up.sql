-- Orders now take their items out of stock when placed and return them when
-- cancelled. Orders placed before this change never took any stock, so they stay
-- false and cancelling one must not add stock that was never removed.
ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS stock_reserved BOOLEAN NOT NULL DEFAULT FALSE;
