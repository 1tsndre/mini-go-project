package dto

import (
	"errors"
	"strings"

	"github.com/1tsndre/mini-go-project/store-service/internal/constant"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type CreateProductRequest struct {
	CategoryID  string `json:"category_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Price       string `json:"price"`
	Stock       int    `json:"stock"`
}

type UpdateProductRequest struct {
	CategoryID  string `json:"category_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Price       string `json:"price"`
	Stock       *int   `json:"stock"`
}

// ProductChanges holds the checked fields of an update; zero values leave a field as it is.
type ProductChanges struct {
	CategoryID  uuid.UUID
	Name        string
	Description string
	Price       *decimal.Decimal
	Stock       *int
}

// ProductFilter's zero values mean no filter.
type ProductFilter struct {
	CategoryID uuid.UUID
	StoreID    uuid.UUID
	Search     string
	MinPrice   *decimal.Decimal
	MaxPrice   *decimal.Decimal
	SortBy     string
	SortOrder  string
	Page       int
	PerPage    int
}

// Exponents are refused: "1e1000000000" would expand to a number gigabytes long.
func ParsePrice(s string) (decimal.Decimal, error) {
	if len(s) > constant.MaxPriceLength || strings.ContainsAny(s, "eE") {
		return decimal.Decimal{}, errors.New(constant.MsgInvalidPrice)
	}
	return decimal.NewFromString(s)
}
