package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/1tsndre/mini-go-project/store-service/internal/constant"
	"github.com/1tsndre/mini-go-project/store-service/internal/dto"
	"github.com/1tsndre/mini-go-project/store-service/internal/model"
	"github.com/1tsndre/mini-go-project/store-service/internal/repository/caches"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const (
	productColumns     = "id, store_id, category_id, name, description, price, stock, image_url, created_at, updated_at"
	productDefaultSort = "created_at"
)

type ProductRepository interface {
	Create(ctx context.Context, product *model.Product) error
	FindAll(ctx context.Context, filter dto.ProductFilter) ([]model.Product, int64, error)
	FindByID(ctx context.Context, id uuid.UUID) (*model.Product, error)
	FindByIDs(ctx context.Context, ids []uuid.UUID) ([]model.Product, error)
	Update(ctx context.Context, product *model.Product, stock *int) error
	// Delete only hides the product, so past orders still point at it.
	Delete(ctx context.Context, id uuid.UUID) error
	UpdateImage(ctx context.Context, product *model.Product) error
}

type productRepository struct {
	db    *sqlx.DB
	cache caches.Cache
}

func NewProductRepository(db *sqlx.DB, cache caches.Cache) ProductRepository {
	return &productRepository{db: db, cache: cache}
}

func (r *productRepository) Create(ctx context.Context, product *model.Product) error {
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO products (store_id, category_id, name, description, price, stock, image_url)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+productColumns,
		product.StoreID, product.CategoryID, product.Name, product.Description,
		product.Price, product.Stock, product.ImageURL,
	).StructScan(product)
	return translateDatabaseError(err)
}

func (r *productRepository) FindByIDs(ctx context.Context, ids []uuid.UUID) ([]model.Product, error) {
	var products []model.Product

	if len(ids) == 0 {
		return nil, nil
	}

	err := r.db.SelectContext(ctx, &products,
		"SELECT "+productColumns+" FROM products WHERE id = ANY($1) AND deleted_at IS NULL", ids)
	return products, translateDatabaseError(err)
}

func (r *productRepository) FindAll(ctx context.Context, filter dto.ProductFilter) ([]model.Product, int64, error) {
	var (
		total    int64
		products = []model.Product{}
		conds    = []string{"deleted_at IS NULL"}
		args     []any
	)

	if filter.CategoryID != uuid.Nil {
		args = append(args, filter.CategoryID)
		conds = append(conds, fmt.Sprintf("category_id = $%d", len(args)))
	}

	if filter.StoreID != uuid.Nil {
		args = append(args, filter.StoreID)
		conds = append(conds, fmt.Sprintf("store_id = $%d", len(args)))
	}

	if filter.Search != "" {
		// Escape the LIKE wildcards % and _, so searching for them matches those characters.
		search := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(filter.Search)
		args = append(args, "%"+search+"%")
		conds = append(conds, fmt.Sprintf("(name ILIKE $%d OR description ILIKE $%d)", len(args), len(args)))
	}

	if filter.MinPrice != nil {
		args = append(args, *filter.MinPrice)
		conds = append(conds, fmt.Sprintf("price >= $%d", len(args)))
	}

	if filter.MaxPrice != nil {
		args = append(args, *filter.MaxPrice)
		conds = append(conds, fmt.Sprintf("price <= $%d", len(args)))
	}

	where := " WHERE " + strings.Join(conds, " AND ")

	if err := r.db.GetContext(ctx, &total, "SELECT COUNT(*) FROM products"+where, args...); err != nil {
		return nil, 0, translateDatabaseError(err)
	}

	sortBy := productDefaultSort
	if constant.ProductSortFields[filter.SortBy] {
		sortBy = filter.SortBy
	}

	sortOrder := constant.SortOrderDesc
	if constant.SortOrders[filter.SortOrder] {
		sortOrder = filter.SortOrder
	}

	// Sorting by id as well fixes the order, so no product repeats or goes missing between pages.
	query := fmt.Sprintf("SELECT %s FROM products%s ORDER BY %s %s, id %s LIMIT $%d OFFSET $%d",
		productColumns, where, sortBy, sortOrder, sortOrder, len(args)+1, len(args)+2)
	args = append(args, filter.PerPage, (filter.Page-1)*filter.PerPage)

	if err := r.db.SelectContext(ctx, &products, query, args...); err != nil {
		return nil, 0, translateDatabaseError(err)
	}
	return products, total, nil
}

func (r *productRepository) FindByID(ctx context.Context, id uuid.UUID) (*model.Product, error) {
	var product model.Product

	cached, err := r.cache.Get(ctx, fmt.Sprintf(constant.KeyProduct, id))
	if err == nil && json.Unmarshal(cached, &product) == nil {
		return &product, nil
	}

	if err := r.db.GetContext(ctx, &product, "SELECT "+productColumns+" FROM products WHERE id = $1 AND deleted_at IS NULL", id); err != nil {
		return nil, translateDatabaseError(err)
	}

	r.cache.Set(ctx, fmt.Sprintf(constant.KeyProduct, id), product, constant.TTLProduct)

	return &product, nil
}

// Update writes stock only when given and never touches image_url, so stale values cannot undo a checkout or an upload.
func (r *productRepository) Update(ctx context.Context, product *model.Product, stock *int) error {
	err := r.db.QueryRowxContext(ctx, `
		UPDATE products
		SET category_id = $1, name = $2, description = $3, price = $4,
			stock = COALESCE($5, stock), updated_at = NOW()
		WHERE id = $6 AND deleted_at IS NULL
		RETURNING `+productColumns,
		product.CategoryID, product.Name, product.Description, product.Price, stock, product.ID,
	).StructScan(product)
	if err != nil {
		return translateDatabaseError(err)
	}

	r.cache.Delete(ctx, fmt.Sprintf(constant.KeyProduct, product.ID))
	return nil
}

func (r *productRepository) Delete(ctx context.Context, id uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx,
		"UPDATE products SET deleted_at = NOW(), updated_at = NOW() WHERE id = $1 AND deleted_at IS NULL", id); err != nil {
		return translateDatabaseError(err)
	}

	r.cache.Delete(ctx, fmt.Sprintf(constant.KeyProduct, id))
	return nil
}

func (r *productRepository) UpdateImage(ctx context.Context, product *model.Product) error {
	err := r.db.QueryRowxContext(ctx, `
		UPDATE products
		SET image_url = $1, updated_at = NOW()
		WHERE id = $2 AND deleted_at IS NULL
		RETURNING `+productColumns,
		product.ImageURL, product.ID,
	).StructScan(product)
	if err != nil {
		return translateDatabaseError(err)
	}

	r.cache.Delete(ctx, fmt.Sprintf(constant.KeyProduct, product.ID))
	return nil
}
