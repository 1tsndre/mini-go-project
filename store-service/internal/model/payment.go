package model

import (
	"time"

	"github.com/1tsndre/mini-go-project/store-service/internal/dto"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type Payment struct {
	ID        uuid.UUID       `db:"id" json:"id"`
	OrderID   uuid.UUID       `db:"order_id" json:"order_id"`
	Method    string          `db:"method" json:"method"`
	Status    string          `db:"status" json:"status"`
	Amount    decimal.Decimal `db:"amount" json:"amount"`
	PaidAt    *time.Time      `db:"paid_at" json:"paid_at"`
	CreatedAt time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt time.Time       `db:"updated_at" json:"updated_at"`
}

func (p *Payment) ToResponse() dto.PaymentResponse {
	return dto.PaymentResponse{
		ID:        p.ID,
		OrderID:   p.OrderID,
		Method:    p.Method,
		Status:    p.Status,
		Amount:    p.Amount,
		PaidAt:    p.PaidAt,
		CreatedAt: p.CreatedAt,
	}
}
