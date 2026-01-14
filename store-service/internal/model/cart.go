package model

import (
	"time"

	"github.com/1tsndre/mini-go-project/store-service/internal/dto"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type Cart struct {
	UserID    uuid.UUID  `json:"user_id"`
	Items     []CartItem `json:"items"`
	UpdatedAt time.Time  `json:"updated_at"`
}

type CartItem struct {
	ProductID uuid.UUID       `db:"product_id" json:"product_id"`
	Name      string          `db:"name" json:"name"`
	Price     decimal.Decimal `db:"price" json:"price"`
	Quantity  int             `db:"quantity" json:"quantity"`
	ImageURL  string          `db:"image_url" json:"image_url"`
}

func (c *Cart) ToResponse() dto.CartResponse {
	var (
		total = decimal.Zero
		items = make([]dto.CartItemResponse, 0, len(c.Items))
	)

	for _, item := range c.Items {
		subtotal := item.Price.Mul(decimal.NewFromInt(int64(item.Quantity)))
		total = total.Add(subtotal)
		items = append(items, dto.CartItemResponse{
			ProductID: item.ProductID,
			Name:      item.Name,
			Price:     item.Price,
			Quantity:  item.Quantity,
			Subtotal:  subtotal,
			ImageURL:  item.ImageURL,
		})
	}

	return dto.CartResponse{
		Items:     items,
		Total:     total,
		UpdatedAt: c.UpdatedAt,
	}
}
