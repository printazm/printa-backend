package admin

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	appMiddleware "github.com/georgemunganga/printa-backend/internal/middleware"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type Handler struct {
	service  Service
	notifier VendorNotifier
}

// VendorNotifier tells a vendor their account standing changed; it must not block.
type VendorNotifier interface {
	VendorStatusChanged(vendorID, status, reason string)
	SubscriptionActivated(vendorID, plan string, endsAt time.Time)
}

// WithNotifier enables vendor notifications for status changes.
func (h *Handler) WithNotifier(n VendorNotifier) *Handler {
	h.notifier = n
	return h
}

// requireUUID answers malformed record IDs with 404 instead of letting the
// database reject them as a server error.
func requireUUID(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := uuid.Parse(chi.URLParam(r, "id")); err != nil {
			respond(w, http.StatusNotFound, map[string]string{"error": "record not found"})
			return
		}
		next(w, r)
	}
}

func NewHandler(service Service) *Handler { return &Handler{service: service} }

// RegisterRoutes registers all admin endpoints under /api/v1/admin — ADMIN role required.
func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Route("/api/v1/admin", func(r chi.Router) {
		r.Use(appMiddleware.RequireRole(appMiddleware.RoleAdmin))

		// Platform stats
		r.Get("/stats", h.getStats)

		// Administrator identity management. These routes are intentionally
		// separate from customer, vendor, staff and cashier account operations.
		r.Get("/administrators", h.listAdministrators)
		r.Post("/administrators", h.createAdministrator)
		r.Patch("/administrators/{id}/status", requireUUID(h.updateAdministratorStatus))

		// Customer, vendor, staff and cashier account management.
		r.Get("/users", h.listUsers)
		r.Get("/users/{id}", requireUUID(h.getUser))
		r.Patch("/users/{id}", requireUUID(h.updateUser))
		r.Delete("/users/{id}", requireUUID(h.deactivateUser))

		// Vendor management
		r.Get("/vendors", h.listVendors)
		r.Get("/vendors/{id}", requireUUID(h.getVendor))
		r.Patch("/vendors/{id}/status", requireUUID(h.updateVendorStatus))

		r.Post("/vendors/{id}/subscription", requireUUID(h.activateSubscription))

		// Order management
		r.Get("/orders", h.listOrders)
		r.Get("/orders/{id}", requireUUID(h.getOrder))

		// Subscription management
		r.Get("/subscriptions", h.listSubscriptions)

		// Audit log
		r.Get("/audit-logs", h.listAuditLogs)
	})
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func respond(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func pageParams(r *http.Request) (int, int) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	return page, pageSize
}

// ── Stats ─────────────────────────────────────────────────────────────────────

func (h *Handler) getStats(w http.ResponseWriter, r *http.Request) {
	stats, err := h.service.GetPlatformStats(r.Context())
	if err != nil {
		respond(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, stats)
}

// ── Users ─────────────────────────────────────────────────────────────────────

func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	page, pageSize := pageParams(r)
	role := r.URL.Query().Get("role")
	search := r.URL.Query().Get("search")

	users, total, err := h.service.ListUsers(r.Context(), role, search, page, pageSize)
	if err != nil {
		respond(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, map[string]interface{}{
		"data":      users,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *Handler) listAdministrators(w http.ResponseWriter, r *http.Request) {
	page, pageSize := pageParams(r)
	administrators, total, err := h.service.ListAdministrators(r.Context(), r.URL.Query().Get("search"), page, pageSize)
	if err != nil {
		respond(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, map[string]interface{}{
		"data":      administrators,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *Handler) createAdministrator(w http.ResponseWriter, r *http.Request) {
	var req CreateAdministratorRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respond(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	administrator, err := h.service.CreateAdministrator(r.Context(), appMiddleware.GetUserID(r), req)
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			code = http.StatusConflict
		}
		respond(w, code, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusCreated, administrator)
}

func (h *Handler) updateAdministratorStatus(w http.ResponseWriter, r *http.Request) {
	var req UpdateAdministratorStatusRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respond(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	administrator, err := h.service.UpdateAdministratorStatus(r.Context(), appMiddleware.GetUserID(r), chi.URLParam(r, "id"), req)
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			code = http.StatusNotFound
		}
		respond(w, code, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, administrator)
}

func (h *Handler) getUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	user, err := h.service.GetUser(r.Context(), id)
	if err != nil {
		code := http.StatusInternalServerError
		if strings.Contains(err.Error(), "not found") {
			code = http.StatusNotFound
		}
		respond(w, code, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, user)
}

func (h *Handler) updateUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req UpdateUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respond(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	adminID := appMiddleware.GetUserID(r)
	user, err := h.service.UpdateUser(r.Context(), adminID, id, req)
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			code = http.StatusNotFound
		}
		respond(w, code, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, user)
}

func (h *Handler) deactivateUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	adminID := appMiddleware.GetUserID(r)
	if err := h.service.DeactivateUser(r.Context(), adminID, id); err != nil {
		respond(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, map[string]string{"message": "user deactivated"})
}

// ── Vendors ───────────────────────────────────────────────────────────────────

func (h *Handler) listVendors(w http.ResponseWriter, r *http.Request) {
	page, pageSize := pageParams(r)
	query := r.URL.Query()
	vendors, total, err := h.service.ListVendors(r.Context(), VendorFilter{
		Status: query.Get("status"), Compliance: query.Get("compliance"), Search: strings.TrimSpace(query.Get("search")),
	}, page, pageSize)
	if err != nil {
		respond(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, map[string]interface{}{
		"data":      vendors,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *Handler) getVendor(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	vendor, err := h.service.GetVendor(r.Context(), id)
	if err != nil {
		code := http.StatusInternalServerError
		if strings.Contains(err.Error(), "not found") {
			code = http.StatusNotFound
		}
		respond(w, code, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, vendor)
}

func (h *Handler) updateVendorStatus(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req UpdateVendorStatusRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respond(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	adminID := appMiddleware.GetUserID(r)
	vendor, err := h.service.UpdateVendorStatus(r.Context(), adminID, id, req)
	if err != nil {
		code := http.StatusInternalServerError
		if strings.Contains(err.Error(), "invalid") {
			code = http.StatusBadRequest
		} else if strings.Contains(err.Error(), "not found") {
			code = http.StatusNotFound
		}
		respond(w, code, map[string]string{"error": err.Error()})
		return
	}
	if h.notifier != nil {
		h.notifier.VendorStatusChanged(vendor.ID, vendor.Status, vendor.StatusReason)
	}
	respond(w, http.StatusOK, vendor)
}

// ── Orders ────────────────────────────────────────────────────────────────────

func (h *Handler) listOrders(w http.ResponseWriter, r *http.Request) {
	page, pageSize := pageParams(r)
	status := r.URL.Query().Get("status")

	orders, total, err := h.service.ListOrders(r.Context(), status, strings.TrimSpace(r.URL.Query().Get("search")), page, pageSize)
	if err != nil {
		respond(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, map[string]interface{}{
		"data":      orders,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *Handler) getOrder(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	o, err := h.service.GetOrder(r.Context(), id)
	if err != nil {
		code := http.StatusInternalServerError
		if strings.Contains(err.Error(), "not found") {
			code = http.StatusNotFound
		}
		respond(w, code, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, o)
}

// ── Subscriptions ─────────────────────────────────────────────────────────────

func (h *Handler) activateSubscription(w http.ResponseWriter, r *http.Request) {
	var req ActivateSubscriptionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respond(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	vendor, err := h.service.ActivateSubscription(r.Context(), appMiddleware.GetUserID(r), chi.URLParam(r, "id"), req)
	if err != nil {
		code := http.StatusInternalServerError
		if strings.Contains(err.Error(), "invalid") {
			code = http.StatusBadRequest
		} else if strings.Contains(err.Error(), "not found") {
			code = http.StatusNotFound
		}
		respond(w, code, map[string]string{"error": err.Error()})
		return
	}
	if h.notifier != nil && vendor.SubscriptionEndsAt != nil {
		h.notifier.SubscriptionActivated(vendor.ID, vendor.TierName, *vendor.SubscriptionEndsAt)
	}
	respond(w, http.StatusOK, vendor)
}

func (h *Handler) listSubscriptions(w http.ResponseWriter, r *http.Request) {
	page, pageSize := pageParams(r)
	status := r.URL.Query().Get("status")

	subs, total, err := h.service.ListSubscriptions(r.Context(), status, page, pageSize)
	if err != nil {
		respond(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, map[string]interface{}{
		"data":      subs,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// ── Audit Logs ────────────────────────────────────────────────────────────────

func (h *Handler) listAuditLogs(w http.ResponseWriter, r *http.Request) {
	page, pageSize := pageParams(r)
	adminID := r.URL.Query().Get("admin_id")
	targetType := r.URL.Query().Get("target_type")

	logs, total, err := h.service.ListAuditLogs(r.Context(), adminID, targetType, page, pageSize)
	if err != nil {
		respond(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, map[string]interface{}{
		"data":      logs,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}
