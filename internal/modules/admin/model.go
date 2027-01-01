package admin

import "time"

// ── Platform Stats ────────────────────────────────────────────────────────────

// PlatformStats is a snapshot of key platform metrics for the admin dashboard.
type PlatformStats struct {
	TotalUsers          int     `json:"total_users"`
	TotalVendors        int     `json:"total_vendors"`
	TotalStores         int     `json:"total_stores"`
	TotalOrders         int     `json:"total_orders"`
	TotalRevenue        float64 `json:"total_revenue"`
	ActiveSubscriptions int     `json:"active_subscriptions"`
	PendingOrders       int     `json:"pending_orders"`
	ProductionJobs      int     `json:"active_production_jobs"`
	ActiveVendors       int     `json:"active_vendors"`
	PendingReviews      int     `json:"pending_vendor_reviews"`
	OpenSubmissions     int     `json:"open_submissions"`
}

// ── User Management ───────────────────────────────────────────────────────────

type AdminUser struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	FirstName string    `json:"first_name"`
	LastName  string    `json:"last_name"`
	Role      string    `json:"role"`
	IsActive  bool      `json:"is_active"`
	Phone     string    `json:"phone,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type UpdateUserRequest struct {
	Role     string `json:"role,omitempty"`
	IsActive *bool  `json:"is_active,omitempty"`
}

// CreateAdministratorRequest intentionally contains no password. Administrator
// access is OTP-only and the required legacy password hash is internally random.
type CreateAdministratorRequest struct {
	Email     string `json:"email"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type UpdateAdministratorStatusRequest struct {
	IsActive bool `json:"is_active"`
}

// ── Vendor Management ─────────────────────────────────────────────────────────

type AdminVendor struct {
	ID           string `json:"id"`
	BusinessName string `json:"business_name"`
	Email        string `json:"email"`
	Phone        string `json:"phone"`
	Status       string `json:"status"`
	StatusReason string `json:"status_reason,omitempty"`
	TierName     string `json:"tier_name"`
	OwnerID      string `json:"owner_id"`
	OwnerName    string `json:"owner_name,omitempty"`
	StoreCount   int    `json:"store_count"`
	// ComplianceStatus is the approval decision: PENDING, APPROVED or REJECTED.
	ComplianceStatus string `json:"compliance_status"`
	ComplianceReason string `json:"compliance_reason,omitempty"`
	// SubscriptionStatus is empty when the vendor never subscribed.
	SubscriptionStatus string     `json:"subscription_status,omitempty"`
	SubscriptionEndsAt *time.Time `json:"subscription_ends_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
}

// VendorFilter narrows the vendor directory. Empty fields match everything.
type VendorFilter struct {
	Status     string
	Compliance string
	Search     string
}

// ActivateSubscriptionRequest records a plan paid for outside the online
// checkout. Time still left on a current plan is kept and extended.
type ActivateSubscriptionRequest struct {
	TierID string `json:"tier_id"`
	Months int    `json:"months"`
	// Note says why, such as a payment reference. It is kept in the audit log.
	Note string `json:"note"`
}

type UpdateVendorStatusRequest struct {
	Status string `json:"status"` // ACTIVE | SUSPENDED | BANNED
	// Reason is shown to the vendor; required unless reactivating.
	Reason string `json:"reason,omitempty"`
}

// ── Order Management ─────────────────────────────────────────────────────────

type AdminOrder struct {
	ID          string `json:"id"`
	OrderNumber string `json:"order_number"`
	StoreID     string `json:"store_id"`
	StoreName   string `json:"store_name,omitempty"`
	VendorName  string `json:"vendor_name,omitempty"`
	CustomerID  string `json:"customer_id,omitempty"`
	// CustomerName is empty for walk-in till sales.
	CustomerName string    `json:"customer_name,omitempty"`
	Channel      string    `json:"channel"`
	Status       string    `json:"status"`
	TotalAmount  float64   `json:"total_amount"`
	Currency     string    `json:"currency"`
	CreatedAt    time.Time `json:"created_at"`
}

// ── Subscription Management ───────────────────────────────────────────────────

type AdminSubscription struct {
	ID         string    `json:"id"`
	VendorID   string    `json:"vendor_id"`
	VendorName string    `json:"vendor_name,omitempty"`
	TierName   string    `json:"tier_name"`
	Status     string    `json:"status"`
	StartDate  time.Time `json:"start_date"`
	EndDate    time.Time `json:"end_date"`
	AutoRenew  bool      `json:"auto_renew"`
}

// ── Audit Log ─────────────────────────────────────────────────────────────────

type AuditLog struct {
	ID         string    `json:"id"`
	AdminID    string    `json:"admin_id"`
	AdminName  string    `json:"admin_name,omitempty"`
	Action     string    `json:"action"`
	TargetType string    `json:"target_type"`
	TargetID   string    `json:"target_id"`
	Details    string    `json:"details"`
	CreatedAt  time.Time `json:"created_at"`
}
