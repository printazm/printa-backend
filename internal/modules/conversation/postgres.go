package conversation

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type Repository interface {
	Create(ctx context.Context, message *Message, assetIDs []uuid.UUID) error
	ListByOrder(ctx context.Context, orderID string) ([]*Message, error)
	MarkReadByOrder(ctx context.Context, orderID, readerID string) error
	GetAttachment(ctx context.Context, orderID, messageID, assetID string) (*Attachment, error)
	Summaries(ctx context.Context, customerID, storeID string) ([]*Summary, error)
}

// senderRoleSQL expects order_messages as m and orders as o.
const senderRoleSQL = `CASE
	WHEN m.sender_id = o.customer_id THEN 'CUSTOMER'
	WHEN EXISTS (SELECT 1 FROM users su WHERE su.id = m.sender_id AND su.role = 'ADMIN') THEN 'SUPPORT'
	ELSE 'STORE' END`

type postgresRepository struct {
	db *sql.DB
}

func NewPostgresRepository(db *sql.DB) Repository {
	return &postgresRepository{db: db}
}

func (r *postgresRepository) Create(ctx context.Context, message *Message, assetIDs []uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if len(assetIDs) > 0 {
		var ownedCount int
		if err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*)
			FROM design_assets
			WHERE id = ANY($1) AND owner_id = $2 AND deleted_at IS NULL`,
			pq.Array(assetIDs), message.SenderID,
		).Scan(&ownedCount); err != nil {
			return err
		}
		if ownedCount != len(assetIDs) {
			return fmt.Errorf("every attachment must be an available asset owned by the message sender")
		}
	}

	if err := tx.QueryRowContext(ctx, `
		INSERT INTO order_messages (id, order_id, sender_id, body)
		VALUES ($1, $2, $3, $4)
		RETURNING created_at, delivered_at, read_at`,
		message.ID, message.OrderID, message.SenderID, message.Body,
	).Scan(&message.CreatedAt, &message.DeliveredAt, &message.ReadAt); err != nil {
		return err
	}

	if err := tx.QueryRowContext(ctx, `SELECT `+senderRoleSQL+`
		FROM order_messages m JOIN orders o ON o.id = m.order_id WHERE m.id = $1`, message.ID).Scan(&message.SenderRole); err != nil {
		return err
	}

	for _, assetID := range assetIDs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO order_message_attachments (message_id, asset_id)
			VALUES ($1, $2)`, message.ID, assetID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *postgresRepository) ListByOrder(ctx context.Context, orderID string) ([]*Message, error) {
	orderUUID, err := uuid.Parse(orderID)
	if err != nil {
		return nil, fmt.Errorf("invalid order ID: %w", err)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT m.id, m.order_id, m.sender_id, m.body, m.created_at, m.delivered_at, m.read_at, `+senderRoleSQL+`
		FROM order_messages m JOIN orders o ON o.id = m.order_id
		WHERE m.order_id = $1
		ORDER BY m.created_at ASC, m.id ASC`, orderUUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var messages []*Message
	messageIDs := make([]uuid.UUID, 0)
	byID := make(map[uuid.UUID]*Message)
	for rows.Next() {
		message := &Message{}
		if err := rows.Scan(
			&message.ID, &message.OrderID, &message.SenderID, &message.Body,
			&message.CreatedAt, &message.DeliveredAt, &message.ReadAt, &message.SenderRole,
		); err != nil {
			return nil, err
		}
		messages = append(messages, message)
		messageIDs = append(messageIDs, message.ID)
		byID[message.ID] = message
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(messageIDs) == 0 {
		return messages, nil
	}

	attachments, err := r.db.QueryContext(ctx, `
		SELECT ma.message_id, da.id, da.owner_id, da.original_name, da.content_type, da.size_bytes
		FROM order_message_attachments ma
		JOIN design_assets da ON da.id = ma.asset_id AND da.deleted_at IS NULL
		WHERE ma.message_id = ANY($1)
		ORDER BY ma.created_at ASC`, pq.Array(messageIDs))
	if err != nil {
		return nil, err
	}
	defer attachments.Close()
	for attachments.Next() {
		var messageID uuid.UUID
		attachment := &Attachment{}
		if err := attachments.Scan(&messageID, &attachment.AssetID, &attachment.OwnerID, &attachment.Name, &attachment.ContentType, &attachment.SizeBytes); err != nil {
			return nil, err
		}
		if message, ok := byID[messageID]; ok {
			message.Attachments = append(message.Attachments, attachment)
		}
	}
	return messages, attachments.Err()
}

func (r *postgresRepository) MarkReadByOrder(ctx context.Context, orderID, readerID string) error {
	orderUUID, err := uuid.Parse(orderID)
	if err != nil {
		return fmt.Errorf("invalid order ID: %w", err)
	}
	readerUUID, err := uuid.Parse(readerID)
	if err != nil {
		return fmt.Errorf("invalid reader ID: %w", err)
	}
	// Read receipts are between the two sides of the order. The customer reads
	// the store's messages; any store team member reads the customer's. One
	// team member opening the chat must not mark a colleague's message to the
	// customer as read, and an administrator looking in marks nothing: that
	// would clear the store's unread count before the store saw the message.
	_, err = r.db.ExecContext(ctx, `
		UPDATE order_messages m
		SET read_at = COALESCE(m.read_at, NOW())
		FROM orders o
		WHERE m.order_id = $1 AND o.id = m.order_id AND m.read_at IS NULL
		  AND m.sender_id <> $2
		  AND (o.customer_id = $2 OR (m.sender_id = o.customer_id
		       AND NOT EXISTS (SELECT 1 FROM users reader WHERE reader.id = $2 AND reader.role = 'ADMIN')))`, orderUUID, readerUUID)
	return err
}

// Summaries returns, for each order with messages, the latest message and the
// number of messages the viewer has not read. customerID scopes to one
// customer's orders; storeID scopes to one store's orders (team view).
func (r *postgresRepository) Summaries(ctx context.Context, customerID, storeID string) ([]*Summary, error) {
	var scope, unreadFor string
	var arg interface{}
	switch {
	case customerID != "":
		id, err := uuid.Parse(customerID)
		if err != nil {
			return nil, fmt.Errorf("invalid customer ID: %w", err)
		}
		arg = id
		scope = "o.customer_id = $1"
		unreadFor = "m.sender_id <> o.customer_id" // messages from the store
	case storeID != "":
		id, err := uuid.Parse(storeID)
		if err != nil {
			return nil, fmt.Errorf("invalid store ID: %w", err)
		}
		arg = id
		scope = "o.store_id = $1"
		unreadFor = "m.sender_id = o.customer_id" // messages from the customer
	default:
		return nil, fmt.Errorf("a customer or store scope is required")
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT o.id, lm.body, lm.sender_id, lm.sender_role, lm.created_at, lm.has_attachments,
		       (SELECT COUNT(*) FROM order_messages m
		        WHERE m.order_id = o.id AND m.read_at IS NULL AND `+unreadFor+`)
		FROM orders o
		JOIN LATERAL (
			SELECT m.id, m.body, m.sender_id, `+senderRoleSQL+` AS sender_role, m.created_at,
			       EXISTS(SELECT 1 FROM order_message_attachments a WHERE a.message_id = m.id) AS has_attachments
			FROM order_messages m WHERE m.order_id = o.id
			ORDER BY m.created_at DESC, m.id DESC LIMIT 1
		) lm ON TRUE
		WHERE `+scope+`
		ORDER BY lm.created_at DESC`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	summaries := make([]*Summary, 0)
	for rows.Next() {
		s := &Summary{}
		if err := rows.Scan(&s.OrderID, &s.LastMessage, &s.LastSenderID, &s.LastSenderRole, &s.LastMessageAt, &s.LastHasAttachments, &s.UnreadCount); err != nil {
			return nil, err
		}
		summaries = append(summaries, s)
	}
	return summaries, rows.Err()
}

func (r *postgresRepository) GetAttachment(ctx context.Context, orderID, messageID, assetID string) (*Attachment, error) {
	orderUUID, err := uuid.Parse(orderID)
	if err != nil {
		return nil, fmt.Errorf("invalid order ID: %w", err)
	}
	messageUUID, err := uuid.Parse(messageID)
	if err != nil {
		return nil, fmt.Errorf("invalid message ID: %w", err)
	}
	assetUUID, err := uuid.Parse(assetID)
	if err != nil {
		return nil, fmt.Errorf("invalid asset ID: %w", err)
	}
	attachment := &Attachment{}
	err = r.db.QueryRowContext(ctx, `
		SELECT da.id, da.owner_id, da.original_name, da.content_type, da.size_bytes
		FROM order_message_attachments ma
		JOIN order_messages m ON m.id = ma.message_id
		JOIN design_assets da ON da.id = ma.asset_id AND da.deleted_at IS NULL
		WHERE m.order_id = $1 AND ma.message_id = $2 AND ma.asset_id = $3`,
		orderUUID, messageUUID, assetUUID,
	).Scan(&attachment.AssetID, &attachment.OwnerID, &attachment.Name, &attachment.ContentType, &attachment.SizeBytes)
	if err != nil {
		return nil, err
	}
	return attachment, nil
}
