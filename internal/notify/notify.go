// Package notify turns order and chat events into user notifications: an
// in-app inbox entry for every recipient, plus an email (through the durable
// outbox worker) when the recipient has an address and email turned on.
package notify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/georgemunganga/printa-backend/internal/modules/notification"
	"github.com/georgemunganga/printa-backend/internal/modules/submission"
)

const (
	appVendor   = "vendor"
	appCustomer = "customer"
	appAdmin    = "admin"

	// supportName is how administrators appear to vendors and customers.
	supportName = "Printa Support"
)

// Notifier sends notifications for domain events. Calls return immediately;
// delivery runs in the background so a slow notification never delays or
// fails the user's request.
type Notifier struct {
	db            *sql.DB
	notifications notification.Service
	prefs         *notification.PreferencesStore
	vendorURL     string
	customerURL   string
	adminURL      string
	logger        *log.Logger
	// run executes background work; tests replace it to run synchronously.
	run func(func())
}

func New(db *sql.DB, notifications notification.Service, prefs *notification.PreferencesStore) *Notifier {
	return &Notifier{
		db:            db,
		notifications: notifications,
		prefs:         prefs,
		vendorURL:     baseURL("VENDOR_PORTAL_URL", "https://vendor.printa.co.zm"),
		customerURL:   baseURL("CUSTOMER_APP_URL", "https://app.printa.co.zm"),
		adminURL:      baseURL("ADMIN_PORTAL_URL", "https://admin.printa.co.zm"),
		logger:        log.Default(),
		run:           func(f func()) { go f() },
	}
}

func baseURL(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return strings.TrimRight(v, "/")
	}
	return fallback
}

type recipient struct {
	ID    string
	Email string
	App   string
}

type orderInfo struct {
	ID             string
	Number         string
	StoreID        string
	StoreName      string
	CustomerID     string
	Channel        string
	Status         string
	Total          float64
	Currency       string
	DeliveryMethod string
	ItemCount      int
}

func (n *Notifier) background(name string, work func(ctx context.Context) error) {
	n.run(func() {
		defer func() {
			if r := recover(); r != nil {
				n.logger.Printf("notify %s panicked: %v", name, r)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := work(ctx); err != nil {
			n.logger.Printf("notify %s: %v", name, err)
		}
	})
}

// ── Events ────────────────────────────────────────────────────────────────────

// MessageSent notifies the other side of an order conversation. A message from
// an administrator goes to both the customer and the store.
func (n *Notifier) MessageSent(orderID, senderID, body string, attachments int) {
	n.background("message", func(ctx context.Context) error {
		order, err := n.loadOrder(ctx, orderID)
		if err != nil {
			return err
		}
		snippet := snippetOf(body, attachments)
		if senderID == order.CustomerID {
			team, err := n.storeTeam(ctx, order.StoreID)
			if err != nil {
				return err
			}
			return n.deliverAll(ctx, team, senderID, message{
				kind: notification.TypeNewMessage, category: categoryMessages, order: order,
				title: fmt.Sprintf("New message on %s", order.Number),
				body:  snippet,
				link:  "/dashboard/chat/" + order.ID,
			})
		}
		sender := order.StoreName
		var recipients []recipient
		fromSupport, err := n.isAdmin(ctx, senderID)
		if err != nil {
			return err
		}
		if fromSupport {
			sender = supportName
			if recipients, err = n.storeTeam(ctx, order.StoreID); err != nil {
				return err
			}
		}
		if order.CustomerID != "" { // empty for walk-in sales
			customer, err := n.loadUser(ctx, order.CustomerID, appCustomer)
			if err != nil {
				return err
			}
			recipients = append(recipients, customer)
		}
		return n.deliverAll(ctx, recipients, senderID, message{
			kind: notification.TypeNewMessage, category: categoryMessages, order: order,
			title: fmt.Sprintf("New message from %s", sender),
			body:  snippet,
			link:  "/dashboard/chat/" + order.ID,
		})
	})
}

// OrderPlaced tells the store team about a new online order.
func (n *Notifier) OrderPlaced(orderID string) {
	n.background("order placed", func(ctx context.Context) error {
		order, err := n.loadOrder(ctx, orderID)
		if err != nil {
			return err
		}
		if order.Channel != "ONLINE" {
			return nil // till sales are created by the store itself
		}
		team, err := n.storeTeam(ctx, order.StoreID)
		if err != nil {
			return err
		}
		fulfilment := "pickup"
		if order.DeliveryMethod == "delivery" {
			fulfilment = "delivery"
		}
		return n.deliverAll(ctx, team, order.CustomerID, message{
			kind: notification.TypeOrderPlaced, category: categoryOrders, order: order,
			title: fmt.Sprintf("New order %s", order.Number),
			body:  fmt.Sprintf("%s %.2f · %d %s · %s. Accept it to start production.", order.Currency, order.Total, order.ItemCount, plural(order.ItemCount, "item", "items"), fulfilment),
			link:  "/dashboard/job/" + order.ID,
		})
	})
}

// OrderStatusChanged tells the customer how their order is progressing.
func (n *Notifier) OrderStatusChanged(orderID, status, actorID string) {
	n.background("order status", func(ctx context.Context) error {
		order, err := n.loadOrder(ctx, orderID)
		if err != nil {
			return err
		}
		if order.CustomerID == "" || order.CustomerID == actorID {
			return nil
		}
		title, body, email := customerStatusText(order, status)
		if title == "" {
			return nil
		}
		customer, err := n.loadUser(ctx, order.CustomerID, appCustomer)
		if err != nil {
			return err
		}
		return n.deliverAll(ctx, []recipient{customer}, actorID, message{
			kind: notification.TypeOrderStatusChanged, category: categoryOrders, order: order,
			title: title, body: body, link: "/dashboard/order/" + order.ID, inAppOnly: !email,
		})
	})
}

// OrderCancelled notifies whichever side did not cancel, or both when an
// administrator did.
func (n *Notifier) OrderCancelled(orderID, actorID string) {
	n.background("order cancelled", func(ctx context.Context) error {
		order, err := n.loadOrder(ctx, orderID)
		if err != nil {
			return err
		}
		if actorID != "" && actorID == order.CustomerID {
			team, err := n.storeTeam(ctx, order.StoreID)
			if err != nil {
				return err
			}
			return n.deliverAll(ctx, team, actorID, message{
				kind: notification.TypeOrderCancelled, category: categoryOrders, order: order,
				title: fmt.Sprintf("Order %s was cancelled", order.Number),
				body:  "The customer cancelled this order. No further action is needed.",
				link:  "/dashboard/job/" + order.ID,
			})
		}
		canceller := order.StoreName
		var teamErr error
		bySupport, err := n.isAdmin(ctx, actorID)
		if err != nil {
			return err
		}
		if bySupport {
			canceller = supportName
			team, err := n.storeTeam(ctx, order.StoreID)
			if err == nil {
				err = n.deliverAll(ctx, team, actorID, message{
					kind: notification.TypeOrderCancelled, category: categoryOrders, order: order,
					title: fmt.Sprintf("Order %s was cancelled", order.Number),
					body:  supportName + " cancelled this order. Please stop any work on it.",
					link:  "/dashboard/job/" + order.ID,
				})
			}
			teamErr = err // still tell the customer
		}
		if order.CustomerID == "" {
			return teamErr
		}
		customer, err := n.loadUser(ctx, order.CustomerID, appCustomer)
		if err != nil {
			return errors.Join(teamErr, err)
		}
		return errors.Join(teamErr, n.deliverAll(ctx, []recipient{customer}, actorID, message{
			kind: notification.TypeOrderCancelled, category: categoryOrders, order: order,
			title: fmt.Sprintf("Order %s was cancelled", order.Number),
			body:  fmt.Sprintf("%s cancelled your order. Open the chat if you have questions.", canceller),
			link:  "/dashboard/order/" + order.ID,
		}))
	})
}

// VendorSubmitted tells administrators a business is waiting for approval.
func (n *Notifier) VendorSubmitted(vendorID string) {
	n.background("vendor submitted", func(ctx context.Context) error {
		name, _, err := n.vendorOwner(ctx, vendorID)
		if err != nil {
			return err
		}
		admins, err := n.administrators(ctx)
		if err != nil {
			return err
		}
		return n.deliverAll(ctx, admins, "", message{
			kind: notification.TypeVendorReview, category: categoryAccount, subjectID: vendorID,
			title: fmt.Sprintf("%s is waiting for approval", name),
			body:  "A new business signed up. It cannot trade until you approve it.",
			link:  "/trust",
		})
	})
}

// VendorComplianceDecided tells the vendor whether their business was approved.
func (n *Notifier) VendorComplianceDecided(vendorID, status, reason string) {
	n.background("vendor compliance", func(ctx context.Context) error {
		name, owner, err := n.vendorOwner(ctx, vendorID)
		if err != nil {
			return err
		}
		msg := message{
			kind: notification.TypeVendorVerified, category: categoryAccount, subjectID: vendorID,
			title: fmt.Sprintf("%s is approved", name),
			body:  "Your business was approved by Printa. You can now trade and appear on the storefront while your subscription is active.",
			link:  "/dashboard",
		}
		if status != "APPROVED" {
			msg.kind = notification.TypeVendorReview
			msg.title = fmt.Sprintf("%s was not approved", name)
			msg.body = "Reason: " + reason
			msg.link = "/dashboard/support"
		}
		return n.deliverAll(ctx, []recipient{owner}, "", msg)
	})
}

// VendorStatusChanged tells the vendor their account was suspended or restored.
func (n *Notifier) VendorStatusChanged(vendorID, status, reason string) {
	n.background("vendor status", func(ctx context.Context) error {
		name, owner, err := n.vendorOwner(ctx, vendorID)
		if err != nil {
			return err
		}
		msg := message{
			kind: notification.TypeVendorSuspended, category: categoryAccount, subjectID: vendorID,
			title: fmt.Sprintf("%s is suspended", name),
			body:  "Your store cannot trade for now. Reason: " + reason,
			link:  "/dashboard/support",
		}
		switch status {
		case "ACTIVE":
			msg.kind = notification.TypeVendorVerified
			msg.title = fmt.Sprintf("%s is active again", name)
			msg.body = "Printa restored your account."
			msg.link = "/dashboard"
		case "BANNED":
			msg.title = fmt.Sprintf("%s has been closed", name)
			msg.body = "Printa closed this account. Reason: " + reason
		}
		return n.deliverAll(ctx, []recipient{owner}, "", msg)
	})
}

// SubscriptionActivated tells the vendor an administrator activated their plan.
func (n *Notifier) SubscriptionActivated(vendorID, plan string, endsAt time.Time) {
	n.background("subscription activated", func(ctx context.Context) error {
		name, owner, err := n.vendorOwner(ctx, vendorID)
		if err != nil {
			return err
		}
		return n.deliverAll(ctx, []recipient{owner}, "", message{
			kind: notification.TypeSubscriptionRenewed, category: categoryAccount, subjectID: vendorID,
			title: fmt.Sprintf("%s plan active for %s", plan, name),
			body:  fmt.Sprintf("Printa activated your subscription. It runs until %s.", endsAt.Format("2 January 2006")),
			link:  "/dashboard/subscription",
		})
	})
}

// SubmissionReceived puts a new support request or feedback in front of
// administrators. Only support requests are emailed.
func (n *Notifier) SubmissionReceived(record submission.Record) {
	n.background("submission received", func(ctx context.Context) error {
		admins, err := n.administrators(ctx)
		if err != nil {
			return err
		}
		kind := "support request"
		if record.SubmissionKind != submission.KindSupport {
			kind = "feedback"
		}
		return n.deliverAll(ctx, admins, "", message{
			kind: notification.TypeSupportRequest, category: categoryAccount, subjectID: record.ID,
			title: fmt.Sprintf("New %s %s: %s", strings.ToLower(string(record.RequesterRole)), kind, record.Subject),
			body:  snippetOf(record.Message, 0),
			link:  "/support", inAppOnly: record.SubmissionKind != submission.KindSupport,
		})
	})
}

// SubmissionAnswered tells the requester their request was handled.
func (n *Notifier) SubmissionAnswered(record submission.Record) {
	n.background("submission answered", func(ctx context.Context) error {
		app := appCustomer
		if record.RequesterRole == submission.RequesterRoleVendor {
			app = appVendor
		}
		requester, err := n.loadUser(ctx, record.RequesterUserID, app)
		if err != nil {
			return err
		}
		body := record.AdminReply
		if body == "" {
			body = "Your request was marked " + strings.ToLower(record.Status) + "."
		}
		return n.deliverAll(ctx, []recipient{requester}, "", message{
			kind: notification.TypeSupportReply, category: categoryAccount, subjectID: record.ID,
			title: fmt.Sprintf("%s replied: %s", supportName, record.Subject),
			body:  body,
			link:  "/dashboard/support",
		})
	})
}

func customerStatusText(order *orderInfo, status string) (title, body string, email bool) {
	delivery := order.DeliveryMethod == "delivery"
	switch strings.ToUpper(status) {
	case "CONFIRMED":
		return fmt.Sprintf("%s accepted your order", order.StoreName),
			fmt.Sprintf("Order %s was accepted and will be printed soon.", order.Number), true
	case "IN_PRODUCTION":
		return fmt.Sprintf("Order %s is printing", order.Number),
			fmt.Sprintf("%s has started printing your order.", order.StoreName), false
	case "READY":
		if delivery {
			return fmt.Sprintf("Order %s is ready", order.Number),
				"Your order is ready and will be delivered soon.", true
		}
		return fmt.Sprintf("Order %s is ready to collect", order.Number),
			fmt.Sprintf("Your order is ready for collection at %s.", order.StoreName), true
	case "DELIVERED":
		if delivery {
			return fmt.Sprintf("Order %s was delivered", order.Number), "Thanks for printing with Printa.", true
		}
		return fmt.Sprintf("Order %s was collected", order.Number), "Thanks for printing with Printa.", true
	case "CANCELLED":
		return fmt.Sprintf("Order %s was cancelled", order.Number),
			fmt.Sprintf("%s cancelled your order. Open the chat if you have questions.", order.StoreName), true
	}
	return "", "", false
}

// ── Delivery ──────────────────────────────────────────────────────────────────

const (
	categoryOrders   = "orders"
	categoryMessages = "messages"
	// categoryAccount notices follow only the overall email switch.
	categoryAccount = "account"
)

type message struct {
	kind     notification.Type
	category string
	// order is set for order events; every other event sets subjectID to the
	// vendor or submission it is about.
	order     *orderInfo
	subjectID string
	title     string
	body      string
	link      string
	inAppOnly bool
}

func (n *Notifier) deliverAll(ctx context.Context, recipients []recipient, excludeID string, msg message) error {
	var errs []error
	seen := map[string]bool{}
	for _, r := range recipients {
		if r.ID == "" || r.ID == excludeID || seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		if err := n.deliver(ctx, r, msg); err != nil {
			errs = append(errs, fmt.Errorf("recipient %s: %w", r.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (n *Notifier) deliver(ctx context.Context, r recipient, msg message) error {
	if msg.order == nil {
		// The same news must not pile up while unread, but an account can be
		// suspended or answered again later.
		var pending bool
		if err := n.db.QueryRowContext(ctx, `
			SELECT EXISTS(SELECT 1 FROM notifications
			WHERE recipient_id = $1 AND type = $2 AND title = $3 AND body = $4 AND status = 'UNREAD' AND metadata->>'subject_id' = $5)`,
			r.ID, string(msg.kind), msg.title, msg.body, msg.subjectID).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return nil
		}
	} else if msg.kind == notification.TypeNewMessage {
		// One unread "new message" per conversation and sender: further messages
		// are visible in the chat itself, so don't stack notifications or emails.
		var pending bool
		if err := n.db.QueryRowContext(ctx, `
			SELECT EXISTS(SELECT 1 FROM notifications
			WHERE recipient_id = $1 AND type = $2 AND status = 'UNREAD' AND title = $3 AND metadata->>'order_id' = $4)`,
			r.ID, string(msg.kind), msg.title, msg.order.ID).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return nil
		}
	} else {
		// Order events happen once (the status machine never repeats a step);
		// skip duplicates from retried requests, e.g. an idempotent re-submit.
		var sent bool
		if err := n.db.QueryRowContext(ctx, `
			SELECT EXISTS(SELECT 1 FROM notifications
			WHERE recipient_id = $1 AND type = $2 AND title = $3 AND metadata->>'order_id' = $4)`,
			r.ID, string(msg.kind), msg.title, msg.order.ID).Scan(&sent); err != nil {
			return err
		}
		if sent {
			return nil
		}
	}

	metadata := map[string]string{"link": msg.link, "app": r.App}
	if msg.order != nil {
		metadata["order_id"] = msg.order.ID
		metadata["order_number"] = msg.order.Number
		metadata["store_id"] = msg.order.StoreID
	} else {
		metadata["subject_id"] = msg.subjectID
	}
	prefs := notification.DefaultPreferences()
	if n.prefs != nil {
		if saved, err := n.prefs.Get(ctx, r.ID); err == nil {
			prefs = saved
		}
	}
	wantsCategory := msg.category == categoryAccount || (msg.category == categoryMessages && prefs.MessageUpdates) || (msg.category == categoryOrders && prefs.OrderUpdates)
	if !msg.inAppOnly && r.Email != "" && prefs.EmailNotifications && wantsCategory {
		metadata["email"] = r.Email
		metadata["email_body"] = fmt.Sprintf("%s\n\n%s\n\nOpen in Printa: %s%s", msg.title, msg.body, n.appURL(r.App), msg.link)
		return n.notifications.Dispatch(ctx, notification.Event{
			Type: msg.kind, RecipientID: r.ID, Title: msg.title, Body: msg.body,
			Priority: notification.PriorityHigh, Metadata: metadata,
		})
	}
	_, err := n.notifications.Create(ctx, notification.CreateRequest{
		RecipientID: r.ID, Type: msg.kind, Title: msg.title, Body: msg.body,
		Priority: notification.PriorityNormal, Metadata: metadata,
	})
	return err
}

func (n *Notifier) appURL(app string) string {
	switch app {
	case appVendor:
		return n.vendorURL
	case appAdmin:
		return n.adminURL
	}
	return n.customerURL
}

// ── Lookups ───────────────────────────────────────────────────────────────────

func (n *Notifier) loadOrder(ctx context.Context, orderID string) (*orderInfo, error) {
	o := &orderInfo{}
	var customerID sql.NullString
	err := n.db.QueryRowContext(ctx, `
		SELECT o.id, o.order_number, o.store_id, s.name, o.customer_id, o.channel, o.status,
		       o.total, o.currency, COALESCE(o.delivery_address->>'method', ''),
		       (SELECT COALESCE(SUM(quantity), 0) FROM order_items WHERE order_id = o.id)
		FROM orders o JOIN stores s ON s.id = o.store_id
		WHERE o.id = $1`, orderID).Scan(&o.ID, &o.Number, &o.StoreID, &o.StoreName, &customerID,
		&o.Channel, &o.Status, &o.Total, &o.Currency, &o.DeliveryMethod, &o.ItemCount)
	if err != nil {
		return nil, fmt.Errorf("load order %s: %w", orderID, err)
	}
	if customerID.Valid {
		o.CustomerID = customerID.String
	}
	return o, nil
}

func (n *Notifier) loadUser(ctx context.Context, userID, app string) (recipient, error) {
	r := recipient{ID: userID, App: app}
	var active bool
	if err := n.db.QueryRowContext(ctx, `SELECT email, is_active FROM users WHERE id = $1`, userID).Scan(&r.Email, &active); err != nil {
		return r, fmt.Errorf("load user %s: %w", userID, err)
	}
	if !active {
		return recipient{}, nil
	}
	return r, nil
}

// isAdmin reports whether the user is a platform administrator.
func (n *Notifier) isAdmin(ctx context.Context, userID string) (bool, error) {
	var admin bool
	err := n.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text = $1 AND role = 'ADMIN')`, userID).Scan(&admin)
	return admin, err
}

func (n *Notifier) administrators(ctx context.Context) ([]recipient, error) {
	rows, err := n.db.QueryContext(ctx, `SELECT id, email FROM users WHERE role = 'ADMIN' AND is_active`)
	if err != nil {
		return nil, fmt.Errorf("load administrators: %w", err)
	}
	defer rows.Close()
	var admins []recipient
	for rows.Next() {
		r := recipient{App: appAdmin}
		if err := rows.Scan(&r.ID, &r.Email); err != nil {
			return nil, err
		}
		admins = append(admins, r)
	}
	return admins, rows.Err()
}

func (n *Notifier) vendorOwner(ctx context.Context, vendorID string) (string, recipient, error) {
	var name, ownerID string
	if err := n.db.QueryRowContext(ctx, `SELECT business_name, owner_id FROM vendors WHERE id = $1`, vendorID).Scan(&name, &ownerID); err != nil {
		return "", recipient{}, fmt.Errorf("load vendor %s: %w", vendorID, err)
	}
	owner, err := n.loadUser(ctx, ownerID, appVendor)
	return name, owner, err
}

// storeTeam is the store's owning vendor plus its active staff.
func (n *Notifier) storeTeam(ctx context.Context, storeID string) ([]recipient, error) {
	rows, err := n.db.QueryContext(ctx, `
		SELECT u.id, u.email FROM stores s
		JOIN vendors v ON v.id = s.vendor_id
		JOIN users u ON u.id = v.owner_id
		WHERE s.id = $1 AND u.is_active
		UNION
		SELECT u.id, u.email FROM store_staff ss
		JOIN users u ON u.id = ss.user_id
		WHERE ss.store_id = $1 AND u.is_active`, storeID)
	if err != nil {
		return nil, fmt.Errorf("load store team: %w", err)
	}
	defer rows.Close()
	var team []recipient
	for rows.Next() {
		r := recipient{App: appVendor}
		if err := rows.Scan(&r.ID, &r.Email); err != nil {
			return nil, err
		}
		team = append(team, r)
	}
	return team, rows.Err()
}

func snippetOf(body string, attachments int) string {
	body = strings.Join(strings.Fields(body), " ")
	if body == "" {
		if attachments == 1 {
			return "Sent an attachment."
		}
		return fmt.Sprintf("Sent %d attachments.", attachments)
	}
	if utf8.RuneCountInString(body) > 140 {
		runes := []rune(body)
		body = string(runes[:140]) + "…"
	}
	return body
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
