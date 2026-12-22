package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"bookingsystem/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresOrderRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresOrderRepository(pool *pgxpool.Pool) *PostgresOrderRepository {
	return &PostgresOrderRepository{pool: pool}
}

func (r *PostgresOrderRepository) CreatePendingOrder(ctx context.Context, order *domain.BookOrder) (*domain.BookOrder, *domain.Book, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// Serialize concurrent requests sharing the same Idempotency-Key so stock is never double-deducted.
	if order.IdempotencyKey != "" {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", order.IdempotencyKey); err != nil {
			return nil, nil, false, fmt.Errorf("failed to acquire idempotency lock: %w", err)
		}

		existing, err := queryOrder(ctx, tx, `
			SELECT order_id, book_id, quantity, total_amount, currency, payment_status,
			       COALESCE(stripe_payment_intent_id, ''), COALESCE(idempotency_key, ''),
			       email, first_name, lastname, phone_number, buyer_address, created_at, updated_at
			FROM book_order
			WHERE idempotency_key = $1
		`, order.IdempotencyKey)
		if err != nil && !errors.Is(err, domain.ErrOrderNotFound) {
			return nil, nil, false, err
		}
		if existing != nil {
			if existing.BookID != order.BookID ||
				existing.Quantity != order.Quantity ||
				!strings.EqualFold(existing.Email, order.Email) {
				return nil, nil, false, domain.ErrIdempotencyConflict
			}

			book, err := queryBook(ctx, tx, existing.BookID)
			if err != nil {
				return nil, nil, false, err
			}
			if err := tx.Commit(ctx); err != nil {
				return nil, nil, false, fmt.Errorf("failed to commit idempotent lookup: %w", err)
			}
			return existing, book, true, nil
		}
	}

	var book domain.Book
	err = tx.QueryRow(ctx, `
		SELECT id, title, author, price, quantity, created_at
		FROM books
		WHERE id = $1
		FOR UPDATE
	`, order.BookID).Scan(
		&book.ID,
		&book.Title,
		&book.Author,
		&book.Price,
		&book.Quantity,
		&book.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUIDErr(err) {
			return nil, nil, false, domain.ErrBookNotFound
		}
		return nil, nil, false, fmt.Errorf("failed to lock book row: %w", err)
	}

	if book.Quantity < order.Quantity {
		return nil, nil, false, domain.ErrInsufficientStock
	}

	if _, err := tx.Exec(ctx, `
		UPDATE books
		SET quantity = quantity - $1
		WHERE id = $2
	`, order.Quantity, book.ID); err != nil {
		return nil, nil, false, fmt.Errorf("failed to reserve book stock: %w", err)
	}
	book.Quantity -= order.Quantity

	// Always compute total amount server-side from the locked book price.
	order.TotalAmount = book.Price * order.Quantity
	order.PaymentStatus = domain.PaymentStatusPending

	var idempotencyArg any
	if order.IdempotencyKey != "" {
		idempotencyArg = order.IdempotencyKey
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO book_order (
			book_id, quantity, total_amount, currency, payment_status,
			idempotency_key, email, first_name, lastname, phone_number, buyer_address
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING order_id, created_at, updated_at
	`,
		order.BookID,
		order.Quantity,
		order.TotalAmount,
		order.Currency,
		string(order.PaymentStatus),
		idempotencyArg,
		order.Email,
		order.FirstName,
		order.LastName,
		order.PhoneNumber,
		order.BuyerAddress,
	).Scan(&order.OrderID, &order.CreatedAt, &order.UpdatedAt)
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to insert book order: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, nil, false, fmt.Errorf("failed to commit pending order: %w", err)
	}

	return order, &book, false, nil
}

func (r *PostgresOrderRepository) AttachPaymentIntent(ctx context.Context, orderID, paymentIntentID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE book_order
		SET stripe_payment_intent_id = $1, updated_at = NOW()
		WHERE order_id = $2
	`, paymentIntentID, orderID)
	if err != nil {
		return fmt.Errorf("failed to attach payment intent: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrOrderNotFound
	}
	return nil
}

func (r *PostgresOrderRepository) CancelPendingOrderAndRestoreStock(ctx context.Context, orderID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin compensation transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var bookID string
	var qty int
	var status string
	err = tx.QueryRow(ctx, `
		SELECT book_id, quantity, payment_status
		FROM book_order
		WHERE order_id = $1
		FOR UPDATE
	`, orderID).Scan(&bookID, &qty, &status)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrOrderNotFound
		}
		return fmt.Errorf("failed to lock order for cancellation: %w", err)
	}

	if status != string(domain.PaymentStatusPending) {
		return nil
	}

	if _, err := tx.Exec(ctx, `
		UPDATE book_order
		SET payment_status = $1, updated_at = NOW()
		WHERE order_id = $2
	`, string(domain.PaymentStatusFailed), orderID); err != nil {
		return fmt.Errorf("failed to mark order failed: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE books
		SET quantity = quantity + $1
		WHERE id = $2
	`, qty, bookID); err != nil {
		return fmt.Errorf("failed to restore book stock: %w", err)
	}

	return tx.Commit(ctx)
}

func (r *PostgresOrderRepository) GetByID(ctx context.Context, orderID string) (*domain.BookOrder, error) {
	return queryOrder(ctx, r.pool, `
		SELECT order_id, book_id, quantity, total_amount, currency, payment_status,
		       COALESCE(stripe_payment_intent_id, ''), COALESCE(idempotency_key, ''),
		       email, first_name, lastname, phone_number, buyer_address, created_at, updated_at
		FROM book_order
		WHERE order_id = $1
	`, orderID)
}

func (r *PostgresOrderRepository) ProcessPaymentSucceeded(
	ctx context.Context,
	eventID, piID string,
	amountReceived int64,
	currency string,
) (*domain.OrderCompletionResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin payment completion tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if eventID != "" {
		inserted, err := recordWebhookEvent(ctx, tx, eventID, "payment_intent.succeeded")
		if err != nil {
			return nil, err
		}
		if !inserted {
			return &domain.OrderCompletionResult{Transitioned: false}, domain.ErrDuplicateWebhookEvent
		}
	}

	order, err := queryOrder(ctx, tx, `
		SELECT order_id, book_id, quantity, total_amount, currency, payment_status,
		       COALESCE(stripe_payment_intent_id, ''), COALESCE(idempotency_key, ''),
		       email, first_name, lastname, phone_number, buyer_address, created_at, updated_at
		FROM book_order
		WHERE stripe_payment_intent_id = $1
		FOR UPDATE
	`, piID)
	if err != nil {
		return nil, err
	}

	book, err := queryBook(ctx, tx, order.BookID)
	if err != nil {
		return nil, err
	}

	if order.PaymentStatus == domain.PaymentStatusCompleted {
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("failed to commit idempotent webhook check: %w", err)
		}
		return &domain.OrderCompletionResult{
			Order:        order,
			Book:         book,
			Transitioned: false,
		}, nil
	}

	if amountReceived != int64(order.TotalAmount) || !strings.EqualFold(currency, order.Currency) {
		return nil, domain.ErrPaymentAmountMismatch
	}

	// If the order had previously been marked failed/canceled (which restored stock), re-reserve safely.
	if order.PaymentStatus == domain.PaymentStatusFailed || order.PaymentStatus == domain.PaymentStatusCanceled {
		tag, err := tx.Exec(ctx, `
			UPDATE books
			SET quantity = quantity - $1
			WHERE id = $2 AND quantity >= $1
		`, order.Quantity, order.BookID)
		if err != nil {
			return nil, fmt.Errorf("failed to re-reserve book stock: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil, domain.ErrInsufficientStock
		}
		book.Quantity -= order.Quantity
	}

	if err := tx.QueryRow(ctx, `
		UPDATE book_order
		SET payment_status = $1, updated_at = NOW()
		WHERE order_id = $2
		RETURNING updated_at
	`, string(domain.PaymentStatusCompleted), order.OrderID).Scan(&order.UpdatedAt); err != nil {
		return nil, fmt.Errorf("failed to mark order completed: %w", err)
	}
	order.PaymentStatus = domain.PaymentStatusCompleted

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit order completion: %w", err)
	}

	return &domain.OrderCompletionResult{
		Order:        order,
		Book:         book,
		Transitioned: true,
	}, nil
}

func (r *PostgresOrderRepository) ProcessPaymentFailed(
	ctx context.Context,
	eventID, piID string,
	targetStatus domain.PaymentStatus,
) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to begin payment failure tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if eventID != "" {
		inserted, err := recordWebhookEvent(ctx, tx, eventID, "payment_intent."+string(targetStatus))
		if err != nil {
			return false, err
		}
		if !inserted {
			return false, domain.ErrDuplicateWebhookEvent
		}
	}

	order, err := queryOrder(ctx, tx, `
		SELECT order_id, book_id, quantity, total_amount, currency, payment_status,
		       COALESCE(stripe_payment_intent_id, ''), COALESCE(idempotency_key, ''),
		       email, first_name, lastname, phone_number, buyer_address, created_at, updated_at
		FROM book_order
		WHERE stripe_payment_intent_id = $1
		FOR UPDATE
	`, piID)
	if err != nil {
		return false, err
	}

	// Only restore stock if transitioning out of pending.
	if order.PaymentStatus != domain.PaymentStatusPending {
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("failed to commit no-op payment failure: %w", err)
		}
		return false, nil
	}

	if _, err := tx.Exec(ctx, `
		UPDATE book_order
		SET payment_status = $1, updated_at = NOW()
		WHERE order_id = $2
	`, string(targetStatus), order.OrderID); err != nil {
		return false, fmt.Errorf("failed to update failed order status: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE books
		SET quantity = quantity + $1
		WHERE id = $2
	`, order.Quantity, order.BookID); err != nil {
		return false, fmt.Errorf("failed to restore book stock: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("failed to commit payment failure: %w", err)
	}

	return true, nil
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func queryOrder(ctx context.Context, q rowQuerier, query string, arg any) (*domain.BookOrder, error) {
	var o domain.BookOrder
	var statusStr string
	err := q.QueryRow(ctx, query, arg).Scan(
		&o.OrderID,
		&o.BookID,
		&o.Quantity,
		&o.TotalAmount,
		&o.Currency,
		&statusStr,
		&o.StripePaymentIntentID,
		&o.IdempotencyKey,
		&o.Email,
		&o.FirstName,
		&o.LastName,
		&o.PhoneNumber,
		&o.BuyerAddress,
		&o.CreatedAt,
		&o.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUIDErr(err) {
			return nil, domain.ErrOrderNotFound
		}
		return nil, fmt.Errorf("failed to query order: %w", err)
	}
	o.PaymentStatus = domain.PaymentStatus(statusStr)
	return &o, nil
}

func queryBook(ctx context.Context, q rowQuerier, bookID string) (*domain.Book, error) {
	var b domain.Book
	err := q.QueryRow(ctx, `
		SELECT id, title, author, price, quantity, created_at
		FROM books
		WHERE id = $1
	`, bookID).Scan(&b.ID, &b.Title, &b.Author, &b.Price, &b.Quantity, &b.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUIDErr(err) {
			return nil, domain.ErrBookNotFound
		}
		return nil, fmt.Errorf("failed to query book: %w", err)
	}
	return &b, nil
}

func recordWebhookEvent(ctx context.Context, tx pgx.Tx, eventID, eventType string) (bool, error) {
	var recorded string
	err := tx.QueryRow(ctx, `
		INSERT INTO stripe_webhook_events (event_id, event_type)
		VALUES ($1, $2)
		ON CONFLICT (event_id) DO NOTHING
		RETURNING event_id
	`, eventID, eventType).Scan(&recorded)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to record webhook event: %w", err)
	}
	return true, nil
}
