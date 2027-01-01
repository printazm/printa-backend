-- Per-user notification preferences (email/SMS toggles and categories).
CREATE TABLE IF NOT EXISTS user_notification_preferences (
    user_id     UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    preferences JSONB       NOT NULL DEFAULT '{}'::jsonb,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Store staff added before account roles were synced kept the CUSTOMER role,
-- which locked them out of every store operation when signing in themselves.
UPDATE users u
SET role = CASE WHEN ss.role = 'CASHIER' THEN 'CASHIER'::user_role ELSE 'STAFF'::user_role END,
    updated_at = NOW()
FROM store_staff ss
WHERE ss.user_id = u.id
  AND u.role = 'CUSTOMER'::user_role;
