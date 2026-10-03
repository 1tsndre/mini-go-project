package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/1tsndre/mini-go-project/store-service/internal/constant"
	"github.com/1tsndre/mini-go-project/store-service/internal/model"
	"github.com/1tsndre/mini-go-project/store-service/internal/repository/caches"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const (
	orderColumns     = "id, user_id, store_id, status, total_amount, shipping_address, created_at, updated_at"
	orderItemColumns = "id, order_id, product_id, quantity, price, created_at"
	paymentColumns   = "id, order_id, method, status, amount, paid_at, created_at, updated_at"
)

type OrderRepository interface {
	// CreateOrdersFromCart reserves stock, inserts the orders from build and empties the cart, all or nothing.
	CreateOrdersFromCart(ctx context.Context, userID uuid.UUID, build func(items []model.CartItem, reserved []model.Product) []*model.Order) ([]*model.Order, error)
	FindByID(ctx context.Context, id uuid.UUID) (*model.Order, error)
	FindByUserID(ctx context.Context, userID uuid.UUID, page, perPage int) ([]model.Order, int64, error)
	FindByStoreID(ctx context.Context, storeID uuid.UUID, page, perPage int) ([]model.Order, int64, error)
	FindPending(ctx context.Context) ([]*model.Order, error)
	// The methods below report false if the order was not in the expected status.
	UpdateStatusIfCurrent(ctx context.Context, id uuid.UUID, fromStatus, toStatus string) (bool, error)
	// CancelAndRestock refunds a successful payment and gives any other payment unpaidStatus.
	CancelAndRestock(ctx context.Context, id uuid.UUID, fromStatus, unpaidStatus string) (bool, error)
	MarkPaymentSucceeded(ctx context.Context, orderID uuid.UUID) (bool, error)
}

type orderRepository struct {
	db    *sqlx.DB
	cache caches.Cache
}

func NewOrderRepository(db *sqlx.DB, cache caches.Cache) OrderRepository {
	return &orderRepository{db: db, cache: cache}
}

func (r *orderRepository) CreateOrdersFromCart(ctx context.Context, userID uuid.UUID, build func(items []model.CartItem, reserved []model.Product) []*model.Order) ([]*model.Order, error) {
	var items []model.CartItem

	// The cart is about to be emptied, so drop the cached copy first.
	if err := r.cache.Delete(ctx, fmt.Sprintf(constant.KeyCart, userID)); err != nil {
		return nil, err
	}

	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, translateDatabaseError(err)
	}
	defer tx.Rollback()

	// FOR UPDATE makes a second checkout of this cart wait, then find it empty.
	// Rows are locked in product_id order everywhere, so two checkouts cannot deadlock.
	err = tx.SelectContext(ctx, &items, `
		SELECT ci.product_id, ci.quantity, p.name
		FROM cart_items ci
		JOIN products p ON p.id = ci.product_id AND p.deleted_at IS NULL
		WHERE ci.user_id = $1
		ORDER BY ci.product_id
		FOR UPDATE OF ci`,
		userID,
	)
	if err != nil {
		return nil, translateDatabaseError(err)
	}
	if len(items) == 0 {
		return nil, ErrCartEmpty
	}

	reserved := make([]model.Product, 0, len(items))
	for _, item := range items {
		var product model.Product
		// stock >= $1 makes the update fail instead of selling more than is in stock.
		err := tx.GetContext(ctx, &product, `
			UPDATE products
			SET stock = stock - $1, updated_at = NOW()
			WHERE id = $2 AND stock >= $1 AND deleted_at IS NULL
			RETURNING `+productColumns,
			item.Quantity, item.ProductID,
		)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf(constant.MsgInsufficientStockFor, ErrInsufficientStock, item.Name)
		}
		if err != nil {
			return nil, translateDatabaseError(err)
		}
		reserved = append(reserved, product)
	}

	orders := build(items, reserved)
	for _, order := range orders {
		err := tx.QueryRowxContext(ctx, `
			INSERT INTO orders (user_id, store_id, status, total_amount, shipping_address)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING `+orderColumns,
			order.UserID, order.StoreID, order.Status, order.TotalAmount, order.ShippingAddress,
		).StructScan(order)
		if err != nil {
			return nil, translateDatabaseError(err)
		}

		for i := range order.OrderItems {
			item := &order.OrderItems[i]
			err := tx.QueryRowxContext(ctx, `
				INSERT INTO order_items (order_id, product_id, quantity, price)
				VALUES ($1, $2, $3, $4)
				RETURNING `+orderItemColumns,
				order.ID, item.ProductID, item.Quantity, item.Price,
			).StructScan(item)
			if err != nil {
				return nil, translateDatabaseError(err)
			}
		}

		err = tx.QueryRowxContext(ctx, `
			INSERT INTO payments (order_id, method, status, amount)
			VALUES ($1, $2, $3, $4)
			RETURNING `+paymentColumns,
			order.ID, order.Payment.Method, order.Payment.Status, order.Payment.Amount,
		).StructScan(order.Payment)
		if err != nil {
			return nil, translateDatabaseError(err)
		}
	}

	if _, err := tx.ExecContext(ctx, "DELETE FROM cart_items WHERE user_id = $1", userID); err != nil {
		return nil, translateDatabaseError(err)
	}

	if err := tx.Commit(); err != nil {
		return nil, translateDatabaseError(err)
	}

	for _, item := range items {
		r.cache.Delete(ctx, fmt.Sprintf(constant.KeyProduct, item.ProductID))
	}
	return orders, nil
}

func (r *orderRepository) FindByID(ctx context.Context, id uuid.UUID) (*model.Order, error) {
	var (
		order    model.Order
		payments []model.Payment
	)

	if err := r.db.GetContext(ctx, &order, "SELECT "+orderColumns+" FROM orders WHERE id = $1", id); err != nil {
		return nil, translateDatabaseError(err)
	}

	if err := r.db.SelectContext(ctx, &order.OrderItems,
		"SELECT "+orderItemColumns+" FROM order_items WHERE order_id = $1 ORDER BY product_id", id); err != nil {
		return nil, translateDatabaseError(err)
	}

	if err := r.db.SelectContext(ctx, &payments, "SELECT "+paymentColumns+" FROM payments WHERE order_id = $1", id); err != nil {
		return nil, translateDatabaseError(err)
	}
	if len(payments) > 0 {
		order.Payment = &payments[0]
	}

	return &order, nil
}

func (r *orderRepository) FindByUserID(ctx context.Context, userID uuid.UUID, page, perPage int) ([]model.Order, int64, error) {
	var (
		total    int64
		orders   []model.Order
		items    []model.OrderItem
		payments []model.Payment
	)

	if err := r.db.GetContext(ctx, &total, "SELECT COUNT(*) FROM orders WHERE user_id = $1", userID); err != nil {
		return nil, 0, translateDatabaseError(err)
	}

	err := r.db.SelectContext(ctx, &orders, `
		SELECT `+orderColumns+`
		FROM orders
		WHERE user_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT $2 OFFSET $3`,
		userID, perPage, (page-1)*perPage,
	)
	if err != nil {
		return nil, 0, translateDatabaseError(err)
	}

	if len(orders) == 0 {
		return orders, total, nil
	}

	ids := make([]uuid.UUID, len(orders))
	byID := make(map[uuid.UUID]*model.Order, len(orders))
	for i := range orders {
		ids[i] = orders[i].ID
		byID[orders[i].ID] = &orders[i]
	}

	if err := r.db.SelectContext(ctx, &items,
		"SELECT "+orderItemColumns+" FROM order_items WHERE order_id = ANY($1) ORDER BY product_id", ids); err != nil {
		return nil, 0, translateDatabaseError(err)
	}
	for _, item := range items {
		order := byID[item.OrderID]
		order.OrderItems = append(order.OrderItems, item)
	}

	if err := r.db.SelectContext(ctx, &payments, "SELECT "+paymentColumns+" FROM payments WHERE order_id = ANY($1)", ids); err != nil {
		return nil, 0, translateDatabaseError(err)
	}
	for i := range payments {
		byID[payments[i].OrderID].Payment = &payments[i]
	}

	return orders, total, nil
}

func (r *orderRepository) FindByStoreID(ctx context.Context, storeID uuid.UUID, page, perPage int) ([]model.Order, int64, error) {
	var (
		total    int64
		orders   []model.Order
		items    []model.OrderItem
		payments []model.Payment
	)

	if err := r.db.GetContext(ctx, &total, "SELECT COUNT(*) FROM orders WHERE store_id = $1", storeID); err != nil {
		return nil, 0, translateDatabaseError(err)
	}

	err := r.db.SelectContext(ctx, &orders, `
		SELECT `+orderColumns+`
		FROM orders
		WHERE store_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT $2 OFFSET $3`,
		storeID, perPage, (page-1)*perPage,
	)
	if err != nil {
		return nil, 0, translateDatabaseError(err)
	}

	if len(orders) == 0 {
		return orders, total, nil
	}

	ids := make([]uuid.UUID, len(orders))
	byID := make(map[uuid.UUID]*model.Order, len(orders))
	for i := range orders {
		ids[i] = orders[i].ID
		byID[orders[i].ID] = &orders[i]
	}

	if err := r.db.SelectContext(ctx, &items,
		"SELECT "+orderItemColumns+" FROM order_items WHERE order_id = ANY($1) ORDER BY product_id", ids); err != nil {
		return nil, 0, translateDatabaseError(err)
	}
	for _, item := range items {
		order := byID[item.OrderID]
		order.OrderItems = append(order.OrderItems, item)
	}

	if err := r.db.SelectContext(ctx, &payments, "SELECT "+paymentColumns+" FROM payments WHERE order_id = ANY($1)", ids); err != nil {
		return nil, 0, translateDatabaseError(err)
	}
	for i := range payments {
		byID[payments[i].OrderID].Payment = &payments[i]
	}

	return orders, total, nil
}

func (r *orderRepository) FindPending(ctx context.Context) ([]*model.Order, error) {
	var orders []*model.Order

	err := r.db.SelectContext(ctx, &orders,
		"SELECT "+orderColumns+" FROM orders WHERE status = $1 ORDER BY created_at",
		constant.OrderStatusPending,
	)
	return orders, translateDatabaseError(err)
}

func (r *orderRepository) UpdateStatusIfCurrent(ctx context.Context, id uuid.UUID, fromStatus, toStatus string) (bool, error) {
	res, err := r.db.ExecContext(ctx,
		"UPDATE orders SET status = $1, updated_at = NOW() WHERE id = $2 AND status = $3",
		toStatus, id, fromStatus,
	)
	if err != nil {
		return false, translateDatabaseError(err)
	}

	rows, err := res.RowsAffected()
	return rows > 0, translateDatabaseError(err)
}

func (r *orderRepository) CancelAndRestock(ctx context.Context, id uuid.UUID, fromStatus, unpaidStatus string) (bool, error) {
	var items []model.OrderItem

	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, translateDatabaseError(err)
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		"UPDATE orders SET status = $1, updated_at = NOW() WHERE id = $2 AND status = $3",
		constant.OrderStatusCancelled, id, fromStatus,
	)
	if err != nil {
		return false, translateDatabaseError(err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return false, translateDatabaseError(err)
	}
	if rows == 0 {
		return false, nil
	}

	// Same product_id order as checkout, so a cancel and a checkout cannot deadlock.
	err = tx.SelectContext(ctx, &items,
		"SELECT "+orderItemColumns+" FROM order_items WHERE order_id = $1 ORDER BY product_id", id)
	if err != nil {
		return false, translateDatabaseError(err)
	}

	for _, item := range items {
		_, err := tx.ExecContext(ctx,
			"UPDATE products SET stock = stock + $1, updated_at = NOW() WHERE id = $2",
			item.Quantity, item.ProductID,
		)
		if err != nil {
			return false, translateDatabaseError(err)
		}
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE payments
		SET status = CASE status WHEN $1 THEN $2 ELSE $3 END, updated_at = NOW()
		WHERE order_id = $4`,
		constant.PaymentStatusSuccess, constant.PaymentStatusRefunded, unpaidStatus, id,
	)
	if err != nil {
		return false, translateDatabaseError(err)
	}

	if err := tx.Commit(); err != nil {
		return false, translateDatabaseError(err)
	}

	for _, item := range items {
		r.cache.Delete(ctx, fmt.Sprintf(constant.KeyProduct, item.ProductID))
	}
	return true, nil
}

func (r *orderRepository) MarkPaymentSucceeded(ctx context.Context, orderID uuid.UUID) (bool, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, translateDatabaseError(err)
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		"UPDATE orders SET status = $1, updated_at = NOW() WHERE id = $2 AND status = $3",
		constant.OrderStatusPaid, orderID, constant.OrderStatusPending,
	)
	if err != nil {
		return false, translateDatabaseError(err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return false, translateDatabaseError(err)
	}
	if rows == 0 {
		return false, nil
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE payments
		SET status = $1, paid_at = NOW(), updated_at = NOW()
		WHERE order_id = $2 AND status = $3`,
		constant.PaymentStatusSuccess, orderID, constant.PaymentStatusPending,
	)
	if err != nil {
		return false, translateDatabaseError(err)
	}

	if err := tx.Commit(); err != nil {
		return false, translateDatabaseError(err)
	}
	return true, nil
}
