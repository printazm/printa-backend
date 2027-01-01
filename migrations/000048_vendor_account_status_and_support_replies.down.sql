DROP INDEX IF EXISTS idx_submission_records_status;
ALTER TABLE submission_records
    DROP COLUMN IF EXISTS handled_at,
    DROP COLUMN IF EXISTS handled_by,
    DROP COLUMN IF EXISTS admin_reply;

DROP INDEX IF EXISTS idx_vendors_status;
ALTER TABLE vendors DROP CONSTRAINT IF EXISTS vendors_status_check;
ALTER TABLE vendors
    DROP COLUMN IF EXISTS status_changed_at,
    DROP COLUMN IF EXISTS status_reason,
    DROP COLUMN IF EXISTS status;
