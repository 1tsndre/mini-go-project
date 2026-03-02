package model

import (
	"encoding/json"
	"time"

	"github.com/1tsndre/mini-go-project/store-service/internal/dto"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type Order struct {
	ID              uuid.UUID       `db:"id" json:"id"`
	UserID          uuid.UUID       `db:"user_id" json:"user_id"`
	StoreID         uuid.UUID       `db:"store_id" json:"store_id"`
	Status          string          `db:"status" json:"status"`
	TotalAmount     decimal.Decimal `db:"total_amount" json:"total_amount"`
	ShippingAddress string          `db:"shipping_address" json:"shipping_address"`
	CreatedAt       time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt       time.Time       `db:"updated_at" json:"updated_at"`

	OrderItems []OrderItem `db:"-" json:"items,omitempty"`
	Payment    *Payment    `db:"-" json:"payment,omitempty"`
}

type OrderItem struct {
	ID        uuid.UUID       `db:"id" json:"id"`
	OrderID   uuid.UUID       `db:"order_id" json:"order_id"`
	ProductID uuid.UUID       `db:"product_id" json:"product_id"`
	Quantity  int             `db:"quantity" json:"quantity"`
	Price     decimal.Decimal `db:"price" json:"price"`
	CreatedAt time.Time       `db:"created_at" json:"created_at"`
}

func (o *Order) CreatedMessage() []byte {
	// Marshalling a map of strings cannot fail, so the error is ignored.
	body, _ := json.Marshal(map[string]string{
		"order_id":     o.ID.String(),
		"user_id":      o.UserID.String(),
		"total_amount": o.TotalAmount.String(),
	})
	return body
}

func (o *Order) ToResponse() dto.OrderResponse {
	resp := dto.OrderResponse{
		ID:              o.ID,
		UserID:          o.UserID,
		StoreID:         o.StoreID,
		Status:          o.Status,
		TotalAmount:     o.TotalAmount,
		ShippingAddress: o.ShippingAddress,
		CreatedAt:       o.CreatedAt,
		UpdatedAt:       o.UpdatedAt,
	}

	for _, item := range o.OrderItems {
		resp.Items = append(resp.Items, dto.OrderItemResponse{
			ID:        item.ID,
			ProductID: item.ProductID,
			Quantity:  item.Quantity,
			Price:     item.Price,
			Subtotal:  item.Price.Mul(decimal.NewFromInt(int64(item.Quantity))),
		})
	}

	if o.Payment != nil {
		payment := o.Payment.ToResponse()
		resp.Payment = &payment
	}

	return resp
}
