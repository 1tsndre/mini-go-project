package constant

import "github.com/shopspring/decimal"

// DECIMAL(15,2) fits 13 digits before the point, so prices must stay below 10^13.
var MaxPrice = decimal.New(1, 13)

const (
	MaxVarcharLength  = 255 // matches the VARCHAR(255) columns
	MaxPasswordBytes  = 72  // bcrypt ignores every byte after the 72nd
	MinPasswordLength = 6

	MaxDescriptionLength     = 5000
	MaxCommentLength         = 2000
	MaxShippingAddressLength = 500

	MinRating = 1
	MaxRating = 5

	PriceDecimals  = 2
	MaxPriceLength = 32

	// A NUL character as written in JSON; PostgreSQL text columns reject it.
	EscapedNUL = `\u0000`
)
