package commerce

import (
	"database/sql"
	"encoding/json"
	"errors"
	m "github.com/georgemunganga/printa-backend/internal/middleware"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"net/http"
	"strconv"
	"strings"
)

type handler struct{ db *sql.DB }

func Register(r chi.Router, db *sql.DB) {
	h := handler{db}
	r.Get("/api/v1/commerce/history", h.history)
	r.Post("/api/v1/commerce/cases", h.change)
}
func fail(w http.ResponseWriter, n int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(n)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
func valid(s string) bool { u, e := uuid.Parse(s); return e == nil && u.String() == s }

const records = `
WITH activity AS (
 SELECT 'ORDER' AS source,id, id AS order_id,NULL::uuid vendor_id, created_at,total amount,currency::text,status::text,channel::text method FROM orders
 UNION ALL SELECT 'PAYMENT',id,CASE WHEN reference_type='ORDER' THEN reference_id::text::uuid END,vendor_id,created_at,amount,currency::text,status::text,provider::text FROM payment_transactions
 UNION ALL SELECT 'POS',id,order_id,NULL::uuid,created_at,amount,currency::text,status::text,payment_method::text FROM pos_transactions
 UNION ALL SELECT 'LEDGER',id,NULL::uuid,vendor_id,created_at,amount_minor/100.0,currency::text,ledger_account::text,entry_type::text FROM wallet_ledger_entries WHERE ledger_account IN ('VENDOR_AVAILABLE','VENDOR_PENDING','VENDOR_HELD') AND $1 IN ('ADMIN','VENDOR')
), scoped AS (
 SELECT a.source,a.id,a.created_at,a.amount,a.currency,a.status,a.method,o.id order_id,o.order_number,o.customer_id,
 CASE WHEN o.id IS NULL THEN '' ELSE COALESCE(NULLIF(trim(concat_ws(' ',u.first_name,u.last_name)),''),'Guest') END customer,
 v.id vendor_id,v.business_name vendor,s.name store
 FROM activity a LEFT JOIN orders o ON o.id=a.order_id LEFT JOIN stores s ON s.id=o.store_id
 LEFT JOIN vendors v ON v.id=COALESCE(s.vendor_id,a.vendor_id) LEFT JOIN users u ON u.id=o.customer_id
 WHERE ($1='ADMIN' OR ($1='CUSTOMER' AND o.customer_id=$2::uuid) OR ($1='VENDOR' AND v.owner_id=$2::uuid))
 AND ($3::uuid IS NULL OR o.customer_id=$3) AND ($4::uuid IS NULL OR v.id=$4)
 ORDER BY a.created_at DESC,a.source,a.id LIMIT 200 OFFSET $5
)
SELECT COALESCE(json_agg(to_jsonb(x)||jsonb_build_object('cases',COALESCE((
 SELECT jsonb_agg(to_jsonb(c)||jsonb_build_object('events',(
 SELECT jsonb_agg(jsonb_build_object('role',e.actor_role,'action',e.action,'note',e.note,'date',e.created_at) ORDER BY e.id)
 FROM commerce_events e WHERE e.case_id=c.id)) ORDER BY c.created_at DESC) FROM commerce_cases c
 WHERE c.order_id=x.order_id AND c.source=x.source AND (x.source='ORDER' OR c.transaction_id=x.id)
),'[]'::jsonb)) ORDER BY x.created_at DESC,x.source,x.id),'[]') FROM scoped x`

func (h handler) history(w http.ResponseWriter, r *http.Request) {
	role := m.GetRole(r)
	if role != m.RoleCustomer && role != m.RoleVendor && role != m.RoleAdmin {
		fail(w, 403, "Owner account required")
		return
	}
	q := r.URL.Query()
	var customer, vendor any
	if s := q.Get("customer"); s != "" {
		if !valid(s) {
			fail(w, 400, "Invalid customer")
			return
		}
		customer = s
	}
	if s := q.Get("vendor"); s != "" {
		if !valid(s) {
			fail(w, 400, "Invalid vendor")
			return
		}
		vendor = s
	}
	offset, e := strconv.Atoi("0" + q.Get("offset"))
	if e != nil || offset < 0 {
		fail(w, 400, "Invalid offset")
		return
	}
	var rows json.RawMessage
	e = h.db.QueryRowContext(r.Context(), records, string(role), m.GetUserID(r), customer, vendor, offset).Scan(&rows)
	if e != nil {
		if !m.ClientDisconnected(w, r) {
			fail(w, 500, "Cannot load activity")
		}
		return
	}
	var wallet json.RawMessage
	if role == m.RoleAdmin && vendor != nil && customer == nil {
		e = h.db.QueryRowContext(r.Context(), `SELECT json_build_object('currency',b.currency,'available',b.available_minor/100.0,'held',b.held_minor/100.0,'pending',b.pending_minor/100.0) FROM vendor_wallet_accounts a JOIN wallet_balance_snapshots b ON a.id=b.wallet_account_id WHERE a.vendor_id=$1`, vendor).Scan(&wallet)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			fail(w, 500, "Cannot load wallet")
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"rows": rows, "wallet": wallet})
}

func next(s, k, a string, admin bool) string {
	if a == "COMMENT" && (s == "OPEN" || s == "APPROVED") {
		return s
	}
	if !admin {
		return ""
	}
	if s == "OPEN" && (a == "REJECTED" || k == "DISPUTE" && a == "RESOLVED" || k == "REFUND" && a == "APPROVED") {
		return a
	}
	if s == "APPROVED" && k == "REFUND" && a == "REFUNDED" {
		return a
	}
	return ""
}
func (h handler) change(w http.ResponseWriter, r *http.Request) {
	var b struct{ Order, Source, Transaction, Case, Action, Note string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&b) != nil || !valid(b.Order) {
		fail(w, 400, "Invalid order")
		return
	}
	b.Note = strings.TrimSpace(b.Note)
	if len(b.Note) < 3 || len(b.Note) > 2000 {
		fail(w, 400, "Enter 3 to 2000 bytes of detail")
		return
	}
	ctx := r.Context()
	role := m.GetRole(r)
	actor := m.GetUserID(r)
	tx, e := h.db.BeginTx(ctx, nil)
	if e != nil {
		fail(w, 500, "Database unavailable")
		return
	}
	defer tx.Rollback()
	var allowed bool
	e = tx.QueryRowContext(ctx, `SELECT $1='ADMIN' OR ($1='VENDOR' AND v.owner_id=$2::uuid) OR ($1='CUSTOMER' AND o.customer_id=$2::uuid) FROM orders o JOIN stores s ON s.id=o.store_id JOIN vendors v ON v.id=s.vendor_id WHERE o.id=$3 FOR UPDATE OF o`, string(role), actor, b.Order).Scan(&allowed)
	if e != nil || !allowed {
		fail(w, 403, "Order unavailable")
		return
	}
	var kind, status, source, id string
	if b.Case == "" {
		if b.Action == "DISPUTE" {
			source = "ORDER"
		} else if b.Action == "REFUND" && valid(b.Transaction) && (b.Source == "PAYMENT" || b.Source == "POS") {
			source = b.Source
			id = b.Transaction
		} else {
			fail(w, 400, "Invalid request")
			return
		}
		kind = b.Action
		status = "OPEN"
	} else {
		if !valid(b.Case) {
			fail(w, 400, "Invalid case")
			return
		}
		e = tx.QueryRowContext(ctx, `SELECT kind,status,source,COALESCE(transaction_id::text,'') FROM commerce_cases WHERE id=$1 AND order_id=$2 FOR UPDATE`, b.Case, b.Order).Scan(&kind, &status, &source, &id)
		if e != nil {
			fail(w, 404, "Case unavailable")
			return
		}
		status = next(status, kind, b.Action, role == m.RoleAdmin)
		if status == "" {
			fail(w, 403, "Action not permitted")
			return
		}
	}
	if kind == "REFUND" && (b.Case == "" || b.Action == "APPROVED" || b.Action == "REFUNDED") {
		q := `SELECT status FROM payment_transactions WHERE id=$1 AND reference_type='ORDER' AND reference_id::text=$2 FOR UPDATE`
		if source == "POS" {
			q = `SELECT status FROM pos_transactions WHERE id=$1 AND order_id=$2 FOR UPDATE`
		}
		var current string
		if tx.QueryRowContext(ctx, q, id, b.Order).Scan(&current) != nil || current != "COMPLETED" {
			fail(w, 409, "A completed payment for this order is required")
			return
		}
		if b.Action == "REFUNDED" {
			if len(b.Note) < 6 {
				fail(w, 400, "Enter the verified refund receipt reference")
				return
			}
			update := `UPDATE payment_transactions SET status='REFUNDED',updated_at=now() WHERE id=$1`
			if source == "POS" {
				update = `UPDATE pos_transactions SET status='REFUNDED',updated_at=now() WHERE id=$1`
			}
			if _, e = tx.ExecContext(ctx, update, id); e != nil {
				fail(w, 409, "Cannot reconcile refund")
				return
			}
		}
	}
	if b.Case == "" {
		e = tx.QueryRowContext(ctx, `INSERT INTO commerce_cases(order_id,kind,source,transaction_id) VALUES($1,$2,$3,NULLIF($4,'')::uuid) RETURNING id`, b.Order, kind, source, id).Scan(&b.Case)
	} else {
		_, e = tx.ExecContext(ctx, "UPDATE commerce_cases SET status=$1 WHERE id=$2", status, b.Case)
	}
	if e == nil {
		_, e = tx.ExecContext(ctx, "INSERT INTO commerce_events(case_id,actor_id,actor_role,action,note) VALUES($1,$2,$3,$4,$5)", b.Case, actor, string(role), b.Action, b.Note)
	}
	if e != nil || tx.Commit() != nil {
		fail(w, 409, "Could not save. Check for an existing case or duplicate receipt.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"id": b.Case, "status": status})
}
