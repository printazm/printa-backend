package order

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"

	"github.com/georgemunganga/printa-backend/internal/trading"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

type postgresRepo struct{ db *sql.DB }

func NewPostgresRepository(db *sql.DB) Repository { return &postgresRepo{db: db} }

// CreateOrder inserts the order and all its items inside a single transaction.
func (r *postgresRepo) CreateOrder(ctx context.Context, o *Order) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO orders
		  (id, store_id, customer_id, order_number, status, channel,
		   subtotal, discount, tax, delivery_fee, delivery_distance_km, total, currency, notes, delivery_address, metadata, idempotency_key, stock_reserved)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,NULLIF($17,''),true)`,
		o.ID, o.StoreID, o.CustomerID, o.OrderNumber, o.Status, o.Channel,
		o.Subtotal, o.Discount, o.Tax, o.DeliveryFee, nullableDistance(o.DeliveryDistanceKM), o.Total, o.Currency, o.Notes,
		nullableJSON(o.DeliveryAddress), nullableJSON(o.Metadata), o.IdempotencyKey)
	if err != nil {
		return fmt.Errorf("insert order: %w", err)
	}
	if err := takeStock(ctx, tx, o); err != nil {
		return err
	}

	for _, item := range o.Items {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO order_items
			  (id, order_id, vendor_store_product_id, quantity, unit_price, line_total, customisation)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			item.ID, o.ID, item.VendorStoreProductID,
			item.Quantity, item.UnitPrice, item.LineTotal,
			nullableJSON(item.Customisation))
		if err != nil {
			return fmt.Errorf("insert order_item: %w", err)
		}
	}

	return tx.Commit()
}

// takeStock removes the ordered quantities from the store's stock. The condition
// is part of the update, so two buyers cannot both take the last item. Products
// are updated in a fixed order so that concurrent orders cannot deadlock.
func takeStock(ctx context.Context, tx *sql.Tx, o *Order) error {
	wanted := make(map[string]int, len(o.Items))
	for _, item := range o.Items {
		wanted[item.VendorStoreProductID.String()] += item.Quantity
	}
	ids := make([]string, 0, len(wanted))
	for id := range wanted {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		result, err := tx.ExecContext(ctx, `
			UPDATE vendor_store_products SET stock_quantity = stock_quantity - $1, updated_at = NOW()
			WHERE id = $2 AND store_id = $3 AND stock_quantity >= $1`, wanted[id], id, o.StoreID)
		if err != nil {
			return fmt.Errorf("take stock: %w", err)
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n > 0 {
			continue
		}
		short := &StockError{}
		if err := tx.QueryRowContext(ctx, `
			SELECT pp.name, vsp.stock_quantity FROM vendor_store_products vsp
			JOIN platform_products pp ON pp.id = vsp.platform_product_id
			WHERE vsp.id = $1`, id).Scan(&short.Name, &short.Left); err != nil {
			return fmt.Errorf("read stock: %w", err)
		}
		return short
	}
	return nil
}

func (r *postgresRepo) GetByIdempotencyKey(ctx context.Context, key string) (*Order, error) {
	o, err := r.scanOrder(r.db.QueryRowContext(ctx, `
		SELECT id,store_id,customer_id,order_number,status,channel,
		       subtotal,discount,tax,delivery_fee,delivery_distance_km,total,currency,COALESCE(notes,''),delivery_address,metadata,created_at,updated_at,
		       (SELECT COALESCE(NULLIF(TRIM(COALESCE(u.first_name,'') || ' ' || COALESCE(u.last_name,'')), ''), u.email) FROM users u WHERE u.id = orders.customer_id),
		       (SELECT s.name FROM stores s WHERE s.id = orders.store_id)
		FROM orders WHERE idempotency_key=$1`, key))
	if err != nil {
		return nil, err
	}
	o.Items, err = r.listItems(ctx, o.ID.String())
	return o, err
}

func (r *postgresRepo) GetOrderByID(ctx context.Context, id string) (*Order, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, err
	}
	o, err := r.scanOrder(r.db.QueryRowContext(ctx, `
		SELECT id,store_id,customer_id,order_number,status,channel,
		       subtotal,discount,tax,delivery_fee,delivery_distance_km,total,currency,COALESCE(notes,''),delivery_address,metadata,created_at,updated_at,
		       (SELECT COALESCE(NULLIF(TRIM(COALESCE(u.first_name,'') || ' ' || COALESCE(u.last_name,'')), ''), u.email) FROM users u WHERE u.id = orders.customer_id),
		       (SELECT s.name FROM stores s WHERE s.id = orders.store_id)
		FROM orders WHERE id=$1`, uid))
	if err != nil {
		return nil, err
	}
	o.Items, err = r.listItems(ctx, o.ID.String())
	return o, err
}

func (r *postgresRepo) GetOrderByNumber(ctx context.Context, orderNumber string) (*Order, error) {
	o, err := r.scanOrder(r.db.QueryRowContext(ctx, `
		SELECT id,store_id,customer_id,order_number,status,channel,
		       subtotal,discount,tax,delivery_fee,delivery_distance_km,total,currency,COALESCE(notes,''),delivery_address,metadata,created_at,updated_at,
		       (SELECT COALESCE(NULLIF(TRIM(COALESCE(u.first_name,'') || ' ' || COALESCE(u.last_name,'')), ''), u.email) FROM users u WHERE u.id = orders.customer_id),
		       (SELECT s.name FROM stores s WHERE s.id = orders.store_id)
		FROM orders WHERE order_number=$1`, orderNumber))
	if err != nil {
		return nil, err
	}
	o.Items, err = r.listItems(ctx, o.ID.String())
	return o, err
}

func (r *postgresRepo) ListOrdersByStore(ctx context.Context, storeID string, status string) ([]*Order, error) {
	query := `SELECT id,store_id,customer_id,order_number,status,channel,
	                 subtotal,discount,tax,delivery_fee,delivery_distance_km,total,currency,COALESCE(notes,''),delivery_address,metadata,created_at,updated_at,
		       (SELECT COALESCE(NULLIF(TRIM(COALESCE(u.first_name,'') || ' ' || COALESCE(u.last_name,'')), ''), u.email) FROM users u WHERE u.id = orders.customer_id),
		       (SELECT s.name FROM stores s WHERE s.id = orders.store_id)
	          FROM orders WHERE store_id=$1`
	args := []interface{}{storeID}
	if status != "" {
		query += ` AND status=$2`
		args = append(args, status)
	}
	query += ` ORDER BY created_at DESC`
	orders, err := r.queryOrders(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	// The vendor queue needs line items (quantity, product, artwork and
	// instructions); this list previously returned orders without them.
	return orders, r.attachItems(ctx, orders)
}

func (r *postgresRepo) ListOrdersByCustomer(ctx context.Context, customerID string) ([]*Order, error) {
	orders, err := r.queryOrders(ctx, `
		SELECT id,store_id,customer_id,order_number,status,channel,
		       subtotal,discount,tax,delivery_fee,delivery_distance_km,total,currency,COALESCE(notes,''),delivery_address,metadata,created_at,updated_at,
		       (SELECT COALESCE(NULLIF(TRIM(COALESCE(u.first_name,'') || ' ' || COALESCE(u.last_name,'')), ''), u.email) FROM users u WHERE u.id = orders.customer_id),
		       (SELECT s.name FROM stores s WHERE s.id = orders.store_id)
		FROM orders WHERE customer_id=$1 ORDER BY created_at DESC`, customerID)
	if err != nil {
		return nil, err
	}
	return orders, r.attachItems(ctx, orders)
}

// attachItems loads the line items for every order in one query.
func (r *postgresRepo) attachItems(ctx context.Context, orders []*Order) error {
	if len(orders) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(orders))
	byID := make(map[uuid.UUID]*Order, len(orders))
	for _, order := range orders {
		ids = append(ids, order.ID)
		byID[order.ID] = order
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT oi.id, oi.order_id, oi.vendor_store_product_id, oi.quantity, oi.unit_price,
		       oi.line_total, oi.customisation, oi.created_at, oi.updated_at,
		       COALESCE(pp.name, ''), COALESCE(pp.category, '')
		FROM order_items oi
		LEFT JOIN vendor_store_products vsp ON vsp.id = oi.vendor_store_product_id
		LEFT JOIN platform_products pp ON pp.id = vsp.platform_product_id
		WHERE oi.order_id = ANY($1) ORDER BY oi.created_at ASC`, pq.Array(ids))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		item := &OrderItem{}
		var customisation []byte
		if err := rows.Scan(&item.ID, &item.OrderID, &item.VendorStoreProductID,
			&item.Quantity, &item.UnitPrice, &item.LineTotal,
			&customisation, &item.CreatedAt, &item.UpdatedAt, &item.ProductName, &item.ProductCategory); err != nil {
			return err
		}
		item.Customisation = customisation
		if order, ok := byID[item.OrderID]; ok {
			order.Items = append(order.Items, item)
		}
	}
	return rows.Err()
}

func (r *postgresRepo) UpdateStatus(ctx context.Context, id string, status OrderStatus) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// The row lock makes simultaneous changes take turns, so an order cannot be
	// cancelled twice, or cancelled and sent to production.
	var current OrderStatus
	var reserved bool
	if err := tx.QueryRowContext(ctx,
		`SELECT status, stock_reserved FROM orders WHERE id=$1 FOR UPDATE`, id).Scan(&current, &reserved); err != nil {
		return err
	}
	if !canTransition(current, status) {
		return fmt.Errorf("cannot transition order from %s to %s", current, status)
	}
	returnStock := reserved && status == StatusCancelled
	if _, err := tx.ExecContext(ctx,
		`UPDATE orders SET status=$1, updated_at=$2, stock_reserved=$3 WHERE id=$4`,
		status, time.Now(), reserved && !returnStock, id); err != nil {
		return err
	}
	if returnStock {
		// Lock in the same order as takeStock.
		if _, err := tx.ExecContext(ctx, `
			SELECT id FROM vendor_store_products
			WHERE id IN (SELECT vendor_store_product_id FROM order_items WHERE order_id=$1)
			ORDER BY id FOR UPDATE`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE vendor_store_products vsp
			SET stock_quantity = vsp.stock_quantity + items.quantity, updated_at = NOW()
			FROM (SELECT vendor_store_product_id, SUM(quantity)::int AS quantity
			      FROM order_items WHERE order_id=$1 GROUP BY vendor_store_product_id) items
			WHERE vsp.id = items.vendor_store_product_id`, id); err != nil {
			return fmt.Errorf("return stock: %w", err)
		}
	}
	return tx.Commit()
}

func (r *postgresRepo) GetStoreProduct(ctx context.Context, storeID, vendorStoreProductID string) (*StoreProduct, error) {
	p := &StoreProduct{}
	err := r.db.QueryRowContext(ctx,
		`SELECT pp.name, vsp.vendor_price, vsp.stock_quantity,
		        vsp.is_available AND s.is_active AND `+trading.MayTrade("s.vendor_id")+`
		 FROM vendor_store_products vsp
		 JOIN stores s ON s.id = vsp.store_id
		 JOIN platform_products pp ON pp.id = vsp.platform_product_id
		 WHERE vsp.id=$1 AND vsp.store_id=$2`,
		vendorStoreProductID, storeID).Scan(&p.Name, &p.Price, &p.Stock, &p.Available)
	return p, err
}

// ── helpers ──────────────────────────────────────────────────────────────────

func (r *postgresRepo) scanOrder(row *sql.Row) (*Order, error) {
	o := &Order{}
	var customerID, customerName, storeName sql.NullString
	var deliveryAddr, metadata []byte
	var deliveryDistance sql.NullFloat64
	err := row.Scan(
		&o.ID, &o.StoreID, &customerID, &o.OrderNumber, &o.Status, &o.Channel,
		&o.Subtotal, &o.Discount, &o.Tax, &o.DeliveryFee, &deliveryDistance, &o.Total, &o.Currency, &o.Notes,
		&deliveryAddr, &metadata, &o.CreatedAt, &o.UpdatedAt, &customerName, &storeName)
	if err != nil {
		return nil, err
	}
	o.CustomerName = customerName.String
	o.StoreName = storeName.String
	if customerID.Valid {
		uid, _ := uuid.Parse(customerID.String)
		o.CustomerID = &uid
	}
	o.DeliveryAddress = deliveryAddr
	o.Metadata = metadata
	if deliveryDistance.Valid {
		o.DeliveryDistanceKM = deliveryDistance.Float64
	}
	return o, nil
}

func (r *postgresRepo) queryOrders(ctx context.Context, query string, args ...interface{}) ([]*Order, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var orders []*Order
	for rows.Next() {
		o := &Order{}
		var customerID, customerName, storeName sql.NullString
		var deliveryAddr, metadata []byte
		var deliveryDistance sql.NullFloat64
		if err := rows.Scan(
			&o.ID, &o.StoreID, &customerID, &o.OrderNumber, &o.Status, &o.Channel,
			&o.Subtotal, &o.Discount, &o.Tax, &o.DeliveryFee, &deliveryDistance, &o.Total, &o.Currency, &o.Notes,
			&deliveryAddr, &metadata, &o.CreatedAt, &o.UpdatedAt, &customerName, &storeName); err != nil {
			return nil, err
		}
		o.CustomerName = customerName.String
		o.StoreName = storeName.String
		if customerID.Valid {
			uid, _ := uuid.Parse(customerID.String)
			o.CustomerID = &uid
		}
		o.DeliveryAddress = deliveryAddr
		o.Metadata = metadata
		if deliveryDistance.Valid {
			o.DeliveryDistanceKM = deliveryDistance.Float64
		}
		orders = append(orders, o)
	}
	return orders, rows.Err()
}

func (r *postgresRepo) listItems(ctx context.Context, orderID string) ([]*OrderItem, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT oi.id, oi.order_id, oi.vendor_store_product_id, oi.quantity, oi.unit_price,
		       oi.line_total, oi.customisation, oi.created_at, oi.updated_at,
		       COALESCE(pp.name, ''), COALESCE(pp.category, '')
		FROM order_items oi
		LEFT JOIN vendor_store_products vsp ON vsp.id = oi.vendor_store_product_id
		LEFT JOIN platform_products pp ON pp.id = vsp.platform_product_id
		WHERE oi.order_id=$1 ORDER BY oi.created_at ASC`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []*OrderItem
	for rows.Next() {
		item := &OrderItem{}
		var customisation []byte
		if err := rows.Scan(&item.ID, &item.OrderID, &item.VendorStoreProductID,
			&item.Quantity, &item.UnitPrice, &item.LineTotal,
			&customisation, &item.CreatedAt, &item.UpdatedAt, &item.ProductName, &item.ProductCategory); err != nil {
			return nil, err
		}
		item.Customisation = customisation
		items = append(items, item)
	}
	return items, nil
}

func nullableJSON(b []byte) interface{} {
	if len(b) == 0 {
		return nil
	}
	return b
}

func nullableDistance(distance float64) interface{} {
	if distance <= 0 {
		return nil
	}
	return distance
}
