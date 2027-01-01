-- The staff role backfill is intentionally not reverted: demoting accounts
-- would lock active staff out again.
DROP TABLE IF EXISTS user_notification_preferences;
