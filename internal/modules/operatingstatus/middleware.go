package operatingstatus

import (
	"net/http"
	"strings"

	"github.com/georgemunganga/printa-backend/internal/middleware"
	"github.com/georgemunganga/printa-backend/internal/modules/vendor"
)

func RequireOperationalVendor(service Service, vendorService vendor.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if operatingStatusExemptRequest(r) {
				next.ServeHTTP(w, r)
				return
			}
			var vendorIDs []string
			switch middleware.GetRole(r) {
			case middleware.RoleVendor:
				vendorProfile, err := vendorService.GetVendor(r.Context(), middleware.GetUserID(r))
				if err != nil {
					respondJSON(w, http.StatusForbidden, map[string]string{"error": "authenticated vendor profile is required"})
					return
				}
				vendorIDs = []string{vendorProfile.ID.String()}
			case middleware.RoleStaff, middleware.RoleCashier:
				// Staff work under the vendor's pause too; otherwise a suspended
				// shop could keep trading through a staff login.
				ids, err := service.StaffVendorIDs(r.Context(), middleware.GetUserID(r))
				if err != nil {
					if middleware.ClientDisconnected(w, r) {
						return
					}
					respondJSON(w, http.StatusInternalServerError, map[string]string{"error": "unable to verify vendor operating status"})
					return
				}
				vendorIDs = ids
			}
			// Someone working for several vendors keeps access while any is open.
			var status *OperatingStatus
			for _, vendorID := range vendorIDs {
				current, err := service.GetStatus(r.Context(), vendorID)
				if err != nil {
					if middleware.ClientDisconnected(w, r) {
						return
					}
					respondJSON(w, http.StatusInternalServerError, map[string]string{"error": "unable to verify vendor operating status"})
					return
				}
				status = current
				if current.Operational {
					break
				}
			}
			if status != nil && !status.Operational {
				respondJSON(w, http.StatusLocked, struct {
					*OperatingStatus
					Code    string `json:"code"`
					Message string `json:"message"`
				}{status, "VENDOR_OPERATIONS_LOCKED", "Store operations are paused. Check your vendor approval and subscription, or contact support."})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func operatingStatusExemptRequest(r *http.Request) bool {
	if operatingStatusExemptPath(r.URL.Path) {
		return true
	}
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/orders/") {
		return true
	}

	// Subscription, invoice, and wallet overview reads are recovery information, not operational
	// actions. The narrow checkout writes below are the only payment-recovery writes permitted
	// while paused; all other billing, wallet, store, and operational writes remain gated.
	if r.Method == http.MethodGet && (strings.HasPrefix(r.URL.Path, "/api/v1/billing/") || r.URL.Path == "/api/v1/vendor/wallet") {
		return true
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/v1/billing/subscription-checkouts" {
		return true
	}
	return r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/billing/subscription-checkouts/") && (strings.HasSuffix(r.URL.Path, "/verify") || strings.HasSuffix(r.URL.Path, "/mobile-money"))
}

func operatingStatusExemptPath(path string) bool {
	return strings.HasPrefix(path, "/api/v1/vendor/operating-status") ||
		strings.HasPrefix(path, "/api/v1/vendor/policies/") ||
		path == "/api/v1/vendor/onboard" ||
		path == "/api/v1/vendor/profile" ||
		strings.HasPrefix(path, "/api/v1/users/") ||
		strings.HasPrefix(path, "/api/v1/orders/customer/") ||
		path == "/api/v1/orders" ||
		strings.HasPrefix(path, "/api/v1/delivery/locations") ||
		(path == "/api/v1/assets/claim" || path == "/api/v1/assets/upload") ||
		strings.HasPrefix(path, "/api/v1/submissions/")
}
