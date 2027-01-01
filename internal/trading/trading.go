// Package trading holds the one definition of which stores customers may order
// from, shared by every query that needs it.
package trading

import "fmt"

// MayTrade returns a SQL condition that is true while the vendor identified by
// vendorIDExpr can accept orders: not suspended, approved by an administrator,
// and holding a current subscription, trial or grace period.
//
// It must agree with operatingstatus.Service, which locks the vendor app by the
// same rules; otherwise customers could order from a store that cannot respond.
func MayTrade(vendorIDExpr string) string {
	return fmt.Sprintf(`EXISTS (
		SELECT 1 FROM vendors tv
		JOIN vendor_compliance_reviews tc ON tc.vendor_id = tv.id AND tc.status = 'APPROVED'
		JOIN vendor_subscriptions ts ON ts.vendor_id = tv.id
		WHERE tv.id = %s AND tv.status = 'ACTIVE' AND (
			(ts.status = 'ACTIVE' AND ts.current_period_end > NOW())
			OR (ts.status = 'TRIAL' AND COALESCE(ts.trial_ends_at, ts.current_period_end) > NOW())
			OR EXISTS (
				SELECT 1 FROM vendor_subscription_grace_periods tg
				WHERE tg.vendor_id = tv.id AND tg.status = 'ACTIVE' AND tg.ends_at > NOW())))`, vendorIDExpr)
}

// SubscriptionStatus returns a SQL expression for a subscription's real status.
// Nothing rewrites a row when its paid period ends, so an ACTIVE row past its
// end date is overdue.
func SubscriptionStatus(alias string) string {
	return fmt.Sprintf(`CASE WHEN %[1]s.status = 'ACTIVE' AND %[1]s.current_period_end <= NOW() THEN 'PAST_DUE' ELSE %[1]s.status END`, alias)
}
