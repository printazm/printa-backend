-- Account standing set by a platform administrator. It is separate from the
-- compliance review (is the business approved?) and the subscription (is it
-- paid?). The admin API already offered these states but nothing stored them.
ALTER TABLE vendors
    ADD COLUMN IF NOT EXISTS status VARCHAR(16) NOT NULL DEFAULT 'ACTIVE',
    ADD COLUMN IF NOT EXISTS status_reason TEXT,
    ADD COLUMN IF NOT EXISTS status_changed_at TIMESTAMPTZ;

ALTER TABLE vendors DROP CONSTRAINT IF EXISTS vendors_status_check;
ALTER TABLE vendors ADD CONSTRAINT vendors_status_check
    CHECK (status IN ('ACTIVE', 'SUSPENDED', 'BANNED'));

CREATE INDEX IF NOT EXISTS idx_vendors_status ON vendors(status);

-- The administrator's answer to a support or feedback submission.
ALTER TABLE submission_records
    ADD COLUMN IF NOT EXISTS admin_reply TEXT,
    ADD COLUMN IF NOT EXISTS handled_by UUID REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS handled_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_submission_records_status
    ON submission_records(status, created_at DESC);
