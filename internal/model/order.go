// Package model defines the application's data and business errors.
package model

import "errors"

type Side string

const (
	Buy  Side = "BUY"
	Sell Side = "SELL"
)

func (s Side) Valid() bool { return s == Buy || s == Sell }

// Order is immutable after insertion. Amount and Price are positive integers;
// Price is the price per unit, not the total value of the order.
type Order struct {
	ID        int64  `json:"orderId"`
	Symbol    string `json:"symbol"`
	Side      Side   `json:"side"`
	Amount    int64  `json:"amount"`
	Price     int64  `json:"price"`
	CreatedAt int64  `json:"-"` // server-generated Unix epoch milliseconds
}

var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrOrderExists          = errors.New("order ID already exists or was previously used")
	ErrOrderNotFound        = errors.New("order not found")
	ErrSymbolNotFound       = errors.New("symbol not found")
	ErrEmptySide            = errors.New("order book side is empty")
	ErrInsufficientQuantity = errors.New("insufficient quantity")
	ErrPriceOverflow        = errors.New("calculated total exceeds int64 range")
)
