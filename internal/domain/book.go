package domain

import (
	"context"
	"time"
)

type PaymentStatus string

const (
	PaymentStatusPending   PaymentStatus = "pending"
	PaymentStatusCompleted PaymentStatus = "completed"
	PaymentStatusFailed    PaymentStatus = "failed"
	PaymentStatusCanceled  PaymentStatus = "canceled"
)

type Book struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Price     int       `json:"price"` // price in minor currency units (e.g. cents)
	Author    string    `json:"author"`
	Quantity  int       `json:"quantity"`
	CreatedAt time.Time `json:"created_at"`
}

type BookOrder struct {
	OrderID               string        `json:"order_id"`
	BookID                string        `json:"book_id"`
	Quantity              int           `json:"quantity"`
	TotalAmount           int           `json:"total_amount"` // total in minor currency units (e.g. cents)
	Currency              string        `json:"currency"`
	PaymentStatus         PaymentStatus `json:"payment_status"`
	StripePaymentIntentID string        `json:"stripe_payment_intent_id,omitempty"`
	IdempotencyKey        string        `json:"idempotency_key,omitempty"`
	Email                 string        `json:"email"`
	FirstName             string        `json:"first_name"`
	LastName              string        `json:"lastname"`
	PhoneNumber           string        `json:"phone_number"`
	BuyerAddress          string        `json:"buyer_address"`
	CreatedAt             time.Time     `json:"created_at"`
	UpdatedAt             time.Time     `json:"updated_at"`
}

// OrderCompletionResult captures the outcome of processing a payment_intent.succeeded webhook.
// Transitioned is true only on the first transition from pending -> completed so emails are sent once.
type OrderCompletionResult struct {
	Order        *BookOrder
	Book         *Book
	Transitioned bool
}

type BookRepository interface {
	Create(ctx context.Context, book *Book) error
	GetByID(ctx context.Context, id string) (*Book, error)
	List(ctx context.Context, search string, limit, offset int) ([]*Book, error)
}

type OrderRepository interface {
	CreatePendingOrder(ctx context.Context, order *BookOrder) (existingOrCreated *BookOrder, book *Book, reused bool, err error)
	AttachPaymentIntent(ctx context.Context, orderID, paymentIntentID string) error
	CancelPendingOrderAndRestoreStock(ctx context.Context, orderID string) error
	GetByID(ctx context.Context, orderID string) (*BookOrder, error)
	ProcessPaymentSucceeded(ctx context.Context, eventID, piID string, amountReceived int64, currency string) (*OrderCompletionResult, error)
	ProcessPaymentFailed(ctx context.Context, eventID, piID string, targetStatus PaymentStatus) (restored bool, err error)
}