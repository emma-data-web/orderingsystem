package domain

import "errors"

var (
	ErrBookNotFound          = errors.New("book not found")
	ErrOrderNotFound         = errors.New("order not found")
	ErrInsufficientStock     = errors.New("insufficient book stock")
	ErrInvalidQuantity       = errors.New("quantity must be greater than zero")
	ErrInvalidPrice          = errors.New("price must be greater than zero")
	ErrDuplicateOrder        = errors.New("duplicate order idempotency key")
	ErrDuplicateWebhookEvent = errors.New("stripe webhook event already processed")
	ErrPaymentAmountMismatch = errors.New("stripe payment amount or currency mismatch")
	ErrIdempotencyConflict   = errors.New("idempotency key reused with different order details")
)
