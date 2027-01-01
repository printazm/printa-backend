package submission

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a submission does not exist.
var ErrNotFound = errors.New("submission not found")

type postgresRepository struct{ db *sql.DB }

func NewPostgresRepository(db *sql.DB) Repository { return &postgresRepository{db: db} }

func (r *postgresRepository) Create(ctx context.Context, input CreateInput) (*Record, error) {
	requesterID, err := uuid.Parse(input.RequesterUserID)
	if err != nil {
		return nil, fmt.Errorf("invalid requester identity")
	}

	record := &Record{}
	err = r.db.QueryRowContext(ctx, `
		INSERT INTO submission_records (requester_user_id, requester_role, submission_kind, topic, subject, message)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, requester_user_id, requester_role, submission_kind, topic, subject, message, status, created_at, updated_at
	`, requesterID, input.RequesterRole, input.SubmissionKind, input.Topic, input.Subject, input.Message).Scan(
		&record.ID, &record.RequesterUserID, &record.RequesterRole, &record.SubmissionKind,
		&record.Topic, &record.Subject, &record.Message, &record.Status, &record.CreatedAt, &record.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return record, nil
}

func (r *postgresRepository) ListForRequester(ctx context.Context, requesterUserID string, requesterRole RequesterRole) ([]Record, error) {
	requesterID, err := uuid.Parse(requesterUserID)
	if err != nil {
		return nil, fmt.Errorf("invalid requester identity")
	}
	return r.list(ctx, `WHERE s.requester_user_id = $1 AND s.requester_role = $2`, requesterID, requesterRole)
}

func (r *postgresRepository) ListForRole(ctx context.Context, requesterRole RequesterRole) ([]Record, error) {
	return r.list(ctx, `WHERE s.requester_role = $1`, requesterRole)
}

// Update records an administrator's answer together with its audit entry. An
// empty reply keeps the one already sent.
func (r *postgresRepository) Update(ctx context.Context, id, adminID, status, reply string) (*Record, error) {
	recordID, err := uuid.Parse(id)
	if err != nil {
		return nil, ErrNotFound
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `
		UPDATE submission_records
		SET status = $2, admin_reply = COALESCE(NULLIF($3, ''), admin_reply),
		    handled_by = $4, handled_at = NOW(), updated_at = NOW()
		WHERE id = $1`, recordID, status, reply, adminID)
	if err != nil {
		return nil, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO admin_audit_logs (admin_id, action, target_type, target_id, details)
		VALUES ($1, 'UPDATE_SUBMISSION', 'submission', $2, $3)`, adminID, recordID,
		fmt.Sprintf("status=%s replied=%t", status, reply != "")); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	records, err := r.list(ctx, `WHERE s.id = $1`, recordID)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, ErrNotFound
	}
	return &records[0], nil
}

func (r *postgresRepository) list(ctx context.Context, where string, args ...any) ([]Record, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.requester_user_id, s.requester_role, s.submission_kind, s.topic, s.subject, s.message, s.status,
		       COALESCE(s.admin_reply, ''), s.handled_at, s.created_at, s.updated_at,
		       TRIM(COALESCE(u.first_name, '') || ' ' || COALESCE(u.last_name, '')), COALESCE(u.email, '')
		FROM submission_records s LEFT JOIN users u ON u.id = s.requester_user_id
		`+where+` ORDER BY s.created_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	records := make([]Record, 0)
	for rows.Next() {
		var record Record
		if err := rows.Scan(&record.ID, &record.RequesterUserID, &record.RequesterRole, &record.SubmissionKind, &record.Topic, &record.Subject, &record.Message, &record.Status,
			&record.AdminReply, &record.HandledAt, &record.CreatedAt, &record.UpdatedAt, &record.RequesterName, &record.RequesterEmail); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}
