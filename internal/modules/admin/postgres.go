package admin

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/georgemunganga/printa-backend/internal/trading"
	"github.com/google/uuid"
)

type postgresRepository struct{ db *sql.DB }

func NewPostgresRepository(db *sql.DB) Repository {
	return &postgresRepository{db: db}
}

// ── Platform Stats ────────────────────────────────────────────────────────────

func (r *postgresRepository) GetPlatformStats(ctx context.Context) (*PlatformStats, error) {
	stats := &PlatformStats{}
	queries := []struct {
		dest  interface{}
		query string
	}{
		{&stats.TotalUsers, "SELECT COUNT(*) FROM users"},
		{&stats.TotalVendors, "SELECT COUNT(*) FROM vendors"},
		{&stats.TotalStores, "SELECT COUNT(*) FROM stores"},
		{&stats.TotalOrders, "SELECT COUNT(*) FROM orders"},
		{&stats.TotalRevenue, "SELECT COALESCE(SUM(total),0) FROM orders WHERE status NOT IN ('CANCELLED')"},
		{&stats.ActiveSubscriptions, "SELECT COUNT(*) FROM vendor_subscriptions WHERE (status = 'ACTIVE' AND current_period_end > NOW()) OR (status = 'TRIAL' AND COALESCE(trial_ends_at, current_period_end) > NOW())"},
		{&stats.PendingOrders, "SELECT COUNT(*) FROM orders WHERE status = 'PENDING'"},
		{&stats.ProductionJobs, "SELECT COUNT(*) FROM production_jobs WHERE status IN ('QUEUED','IN_PROGRESS')"},
		{&stats.ActiveVendors, "SELECT COUNT(*) FROM vendors v WHERE " + trading.MayTrade("v.id")},
		{&stats.PendingReviews, "SELECT COUNT(*) FROM vendor_compliance_reviews WHERE status = 'PENDING'"},
		{&stats.OpenSubmissions, "SELECT COUNT(*) FROM submission_records WHERE status = 'NEW'"},
	}
	for _, q := range queries {
		if err := r.db.QueryRowContext(ctx, q.query).Scan(q.dest); err != nil {
			return nil, fmt.Errorf("stats query failed: %w", err)
		}
	}
	return stats, nil
}

// ── User Management ───────────────────────────────────────────────────────────

func (r *postgresRepository) ListUsers(ctx context.Context, role, search string, limit, offset int) ([]AdminUser, int, error) {
	where := []string{"1=1"}
	args := []interface{}{}
	idx := 1

	if role != "" {
		where = append(where, fmt.Sprintf("role::text = $%d", idx))
		args = append(args, role)
		idx++
	}
	if search != "" {
		where = append(where, fmt.Sprintf("(email ILIKE $%d OR CONCAT_WS(' ', first_name, last_name) ILIKE $%d OR phone ILIKE $%d)", idx, idx, idx))
		args = append(args, "%"+search+"%")
		idx++
	}

	whereClause := strings.Join(where, " AND ")
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM users WHERE %s", whereClause)
	var total int
	if err := r.db.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT id, email, COALESCE(first_name,''), COALESCE(last_name,''), role, is_active, COALESCE(phone,''), COALESCE(created_at, NOW())
		FROM users WHERE %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d`, whereClause, idx, idx+1)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	users := make([]AdminUser, 0)
	for rows.Next() {
		var u AdminUser
		if err := rows.Scan(&u.ID, &u.Email, &u.FirstName, &u.LastName, &u.Role, &u.IsActive, &u.Phone, &u.CreatedAt); err != nil {
			return nil, 0, err
		}
		users = append(users, u)
	}
	return users, total, rows.Err()
}

func (r *postgresRepository) GetUser(ctx context.Context, id string) (*AdminUser, error) {
	var u AdminUser
	err := r.db.QueryRowContext(ctx, `
		SELECT id, email, COALESCE(first_name,''), COALESCE(last_name,''), role, is_active, COALESCE(phone,''), COALESCE(created_at, NOW())
		FROM users WHERE id = $1`, id).
		Scan(&u.ID, &u.Email, &u.FirstName, &u.LastName, &u.Role, &u.IsActive, &u.Phone, &u.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("user not found: %s", id)
	}
	return &u, err
}

func (r *postgresRepository) UpdateUser(ctx context.Context, id string, req UpdateUserRequest) (*AdminUser, error) {
	sets := []string{"updated_at = NOW()"}
	args := []interface{}{}
	idx := 1

	if req.Role != "" {
		sets = append(sets, fmt.Sprintf("role = $%d", idx))
		args = append(args, req.Role)
		idx++
	}
	if req.IsActive != nil {
		sets = append(sets, fmt.Sprintf("is_active = $%d", idx))
		args = append(args, *req.IsActive)
		idx++
	}

	args = append(args, id)
	query := fmt.Sprintf("UPDATE users SET %s WHERE id = $%d", strings.Join(sets, ", "), idx)
	if _, err := r.db.ExecContext(ctx, query, args...); err != nil {
		return nil, err
	}
	return r.GetUser(ctx, id)
}

func (r *postgresRepository) DeactivateUser(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, "UPDATE users SET is_active = false, updated_at = NOW() WHERE id = $1", id)
	return err
}

func (r *postgresRepository) CreateAdministrator(ctx context.Context, request CreateAdministratorRequest, passwordHash string) (*AdminUser, error) {
	id := uuid.New().String()
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO users (id, email, password_hash, first_name, last_name, role, is_active)
		VALUES ($1, $2, $3, $4, $5, 'ADMIN', true)`,
		id, request.Email, passwordHash, request.FirstName, request.LastName)
	if err != nil {
		return nil, err
	}
	return r.GetUser(ctx, id)
}

func (r *postgresRepository) CountActiveAdministrators(ctx context.Context) (int, error) {
	var total int
	err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE role = 'ADMIN' AND is_active = true").Scan(&total)
	return total, err
}

// ── Vendor Management ─────────────────────────────────────────────────────────

// A vendor's contact details are its owner's account details; approval and
// subscription live in their own tables.
var vendorColumns = `v.id, v.business_name, COALESCE(u.email,''), COALESCE(u.phone,''), v.status,
		       COALESCE(v.status_reason,''), COALESCE(vt.name,''), v.owner_id,
		       TRIM(COALESCE(u.first_name,'') || ' ' || COALESCE(u.last_name,'')),
		       (SELECT COUNT(*) FROM stores s WHERE s.vendor_id = v.id AND s.is_active),
		       COALESCE(cr.status,'PENDING'), COALESCE(cr.decision_reason,''),
		       COALESCE(` + trading.SubscriptionStatus("vs") + `,''), vs.current_period_end,
		       COALESCE(v.created_at, NOW())`

const vendorFrom = `FROM vendors v
		LEFT JOIN users u ON u.id = v.owner_id
		LEFT JOIN vendor_compliance_reviews cr ON cr.vendor_id = v.id
		LEFT JOIN vendor_subscriptions vs ON vs.vendor_id = v.id
		LEFT JOIN vendor_tiers vt ON vt.id = COALESCE(vs.tier_id, v.tier_id)`

func scanVendor(scan func(...interface{}) error) (*AdminVendor, error) {
	v := &AdminVendor{}
	err := scan(&v.ID, &v.BusinessName, &v.Email, &v.Phone, &v.Status, &v.StatusReason, &v.TierName,
		&v.OwnerID, &v.OwnerName, &v.StoreCount, &v.ComplianceStatus, &v.ComplianceReason,
		&v.SubscriptionStatus, &v.SubscriptionEndsAt, &v.CreatedAt)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func (r *postgresRepository) ListVendors(ctx context.Context, filter VendorFilter, limit, offset int) ([]AdminVendor, int, error) {
	where := []string{"1=1"}
	args := []interface{}{}
	idx := 1

	if filter.Status != "" {
		where = append(where, fmt.Sprintf("v.status = $%d", idx))
		args = append(args, filter.Status)
		idx++
	}
	if filter.Compliance != "" {
		where = append(where, fmt.Sprintf("COALESCE(cr.status,'PENDING') = $%d", idx))
		args = append(args, filter.Compliance)
		idx++
	}
	if filter.Search != "" {
		where = append(where, fmt.Sprintf("(v.business_name ILIKE $%d OR u.email ILIKE $%d)", idx, idx))
		args = append(args, "%"+filter.Search+"%")
		idx++
	}

	whereClause := strings.Join(where, " AND ")
	countQuery := fmt.Sprintf("SELECT COUNT(*) %s WHERE %s", vendorFrom, whereClause)
	var total int
	if err := r.db.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT %s %s
		WHERE %s
		ORDER BY v.created_at DESC
		LIMIT $%d OFFSET $%d`, vendorColumns, vendorFrom, whereClause, idx, idx+1)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	vendors := make([]AdminVendor, 0)
	for rows.Next() {
		v, err := scanVendor(rows.Scan)
		if err != nil {
			return nil, 0, err
		}
		vendors = append(vendors, *v)
	}
	return vendors, total, rows.Err()
}

func (r *postgresRepository) GetVendor(ctx context.Context, id string) (*AdminVendor, error) {
	v, err := scanVendor(r.db.QueryRowContext(ctx, "SELECT "+vendorColumns+" "+vendorFrom+" WHERE v.id = $1", id).Scan)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("vendor not found: %s", id)
	}
	return v, err
}

func (r *postgresRepository) UpdateVendorStatus(ctx context.Context, id, status, reason string) (*AdminVendor, error) {
	_, err := r.db.ExecContext(ctx, `
		UPDATE vendors SET status = $1, status_reason = NULLIF($2, ''),
		       status_changed_at = NOW(), updated_at = NOW()
		WHERE id = $3`, status, reason, id)
	if err != nil {
		return nil, err
	}
	return r.GetVendor(ctx, id)
}

// ── Order Management ─────────────────────────────────────────────────────────

const orderColumns = `o.id, o.order_number, o.store_id, COALESCE(s.name,''), COALESCE(v.business_name,''),
		       COALESCE(o.customer_id::text,''),
		       COALESCE(NULLIF(TRIM(COALESCE(c.first_name,'') || ' ' || COALESCE(c.last_name,'')), ''), c.email, ''),
		       o.channel, o.status, o.total, o.currency, o.created_at`

const orderFrom = `FROM orders o
		LEFT JOIN stores s ON s.id = o.store_id
		LEFT JOIN vendors v ON v.id = s.vendor_id
		LEFT JOIN users c ON c.id = o.customer_id`

func scanOrder(scan func(...interface{}) error) (*AdminOrder, error) {
	o := &AdminOrder{}
	err := scan(&o.ID, &o.OrderNumber, &o.StoreID, &o.StoreName, &o.VendorName, &o.CustomerID, &o.CustomerName,
		&o.Channel, &o.Status, &o.TotalAmount, &o.Currency, &o.CreatedAt)
	if err != nil {
		return nil, err
	}
	return o, nil
}

func (r *postgresRepository) ListOrders(ctx context.Context, status, search string, limit, offset int) ([]AdminOrder, int, error) {
	where := "1=1"
	args := []interface{}{}
	idx := 1

	if status != "" {
		where += fmt.Sprintf(" AND o.status = $%d", idx)
		args = append(args, status)
		idx++
	}
	if search != "" {
		where += fmt.Sprintf(" AND (o.order_number ILIKE $%d OR s.name ILIKE $%d OR c.email ILIKE $%d OR CONCAT_WS(' ', c.first_name, c.last_name) ILIKE $%d)", idx, idx, idx, idx)
		args = append(args, "%"+search+"%")
		idx++
	}

	var total int
	if err := r.db.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) %s WHERE %s", orderFrom, where), args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT %s %s
		WHERE %s
		ORDER BY o.created_at DESC
		LIMIT $%d OFFSET $%d`, orderColumns, orderFrom, where, idx, idx+1)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	orders := make([]AdminOrder, 0)
	for rows.Next() {
		o, err := scanOrder(rows.Scan)
		if err != nil {
			return nil, 0, err
		}
		orders = append(orders, *o)
	}
	return orders, total, rows.Err()
}

func (r *postgresRepository) GetOrder(ctx context.Context, id string) (*AdminOrder, error) {
	o, err := scanOrder(r.db.QueryRowContext(ctx, "SELECT "+orderColumns+" "+orderFrom+" WHERE o.id = $1", id).Scan)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("order not found: %s", id)
	}
	return o, err
}

// ── Subscription Management ───────────────────────────────────────────────────

func (r *postgresRepository) ActivateSubscription(ctx context.Context, adminID, vendorID string, req ActivateSubscriptionRequest) (*AdminVendor, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var plan string
	if err := tx.QueryRowContext(ctx, "SELECT name FROM vendor_tiers WHERE id = $1", req.TierID).Scan(&plan); err == sql.ErrNoRows {
		return nil, fmt.Errorf("invalid request: this plan does not exist")
	} else if err != nil {
		return nil, err
	}
	// Also locks the vendor so two administrators cannot extend at once.
	result, err := tx.ExecContext(ctx, "UPDATE vendors SET tier_id = $1, updated_at = NOW() WHERE id = $2", req.TierID, vendorID)
	if err != nil {
		return nil, err
	}
	if changed, err := result.RowsAffected(); err != nil {
		return nil, err
	} else if changed == 0 {
		return nil, fmt.Errorf("vendor not found: %s", vendorID)
	}
	var endsAt time.Time
	err = tx.QueryRowContext(ctx, `
		INSERT INTO vendor_subscriptions AS vs
		  (vendor_id, tier_id, status, billing_cycle, current_period_start, current_period_end, auto_renew)
		VALUES ($1, $2, 'ACTIVE', 'MONTHLY', NOW(), NOW() + make_interval(months => $3), false)
		ON CONFLICT (vendor_id) DO UPDATE SET
		  tier_id = EXCLUDED.tier_id, status = 'ACTIVE',
		  current_period_start = CASE WHEN vs.status IN ('ACTIVE','TRIAL') AND vs.current_period_end > NOW()
		                              THEN vs.current_period_start ELSE NOW() END,
		  current_period_end = CASE WHEN vs.status IN ('ACTIVE','TRIAL') AND vs.current_period_end > NOW()
		                            THEN vs.current_period_end ELSE NOW() END + make_interval(months => $3),
		  trial_ends_at = NULL, cancelled_at = NULL, cancel_reason = NULL, updated_at = NOW()
		RETURNING current_period_end`, vendorID, req.TierID, req.Months).Scan(&endsAt)
	if err != nil {
		return nil, fmt.Errorf("activate subscription: %w", err)
	}
	details := fmt.Sprintf("plan=%s months=%d until=%s %s", plan, req.Months, endsAt.Format("2006-01-02"), req.Note)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO admin_audit_logs (admin_id, action, target_type, target_id, details)
		VALUES ($1, 'ACTIVATE_SUBSCRIPTION', 'vendor', $2, $3)`, adminID, vendorID, details); err != nil {
		return nil, fmt.Errorf("audit subscription: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.GetVendor(ctx, vendorID)
}

func (r *postgresRepository) ListSubscriptions(ctx context.Context, status string, limit, offset int) ([]AdminSubscription, int, error) {
	where := "1=1"
	args := []interface{}{}
	idx := 1

	if status != "" {
		where = fmt.Sprintf("%s = $%d", trading.SubscriptionStatus("vs"), idx)
		args = append(args, status)
		idx++
	}

	var total int
	if err := r.db.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM vendor_subscriptions vs WHERE %s", where), args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT vs.id, vs.vendor_id, COALESCE(v.business_name,''), COALESCE(vt.name,''),
		       %s, vs.current_period_start, vs.current_period_end, vs.auto_renew
		FROM vendor_subscriptions vs
		LEFT JOIN vendors v ON vs.vendor_id = v.id
		LEFT JOIN vendor_tiers vt ON vs.tier_id = vt.id
		WHERE %s
		ORDER BY vs.created_at DESC
		LIMIT $%d OFFSET $%d`, trading.SubscriptionStatus("vs"), where, idx, idx+1)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	subs := make([]AdminSubscription, 0)
	for rows.Next() {
		var s AdminSubscription
		if err := rows.Scan(&s.ID, &s.VendorID, &s.VendorName, &s.TierName, &s.Status, &s.StartDate, &s.EndDate, &s.AutoRenew); err != nil {
			return nil, 0, err
		}
		subs = append(subs, s)
	}
	return subs, total, rows.Err()
}

// ── Audit Log ─────────────────────────────────────────────────────────────────

func (r *postgresRepository) CreateAuditLog(ctx context.Context, log AuditLog) error {
	log.ID = uuid.New().String()
	log.CreatedAt = time.Now()
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO admin_audit_logs (id, admin_id, action, target_type, target_id, details, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		log.ID, log.AdminID, log.Action, log.TargetType, log.TargetID, log.Details, log.CreatedAt)
	return err
}

func (r *postgresRepository) ListAuditLogs(ctx context.Context, adminID, targetType string, limit, offset int) ([]AuditLog, int, error) {
	where := []string{"1=1"}
	args := []interface{}{}
	idx := 1

	if adminID != "" {
		where = append(where, fmt.Sprintf("admin_id = $%d", idx))
		args = append(args, adminID)
		idx++
	}
	if targetType != "" {
		where = append(where, fmt.Sprintf("target_type = $%d", idx))
		args = append(args, targetType)
		idx++
	}

	whereClause := strings.Join(where, " AND ")
	var total int
	if err := r.db.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM admin_audit_logs WHERE %s", whereClause), args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	query := fmt.Sprintf(`
		SELECT id, admin_id,
		       COALESCE((SELECT COALESCE(NULLIF(TRIM(COALESCE(u.first_name,'') || ' ' || COALESCE(u.last_name,'')), ''), u.email)
		                 FROM users u WHERE u.id = admin_id), ''),
		       action, target_type, COALESCE(target_id::text,''), COALESCE(details,''), created_at
		FROM admin_audit_logs WHERE %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d`, whereClause, idx, idx+1)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	logs := make([]AuditLog, 0)
	for rows.Next() {
		var l AuditLog
		if err := rows.Scan(&l.ID, &l.AdminID, &l.AdminName, &l.Action, &l.TargetType, &l.TargetID, &l.Details, &l.CreatedAt); err != nil {
			return nil, 0, err
		}
		logs = append(logs, l)
	}
	return logs, total, rows.Err()
}
