ALTER TABLE books
    ADD COLUMN IF NOT EXISTS created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ADD CONSTRAINT chk_books_quantity_non_negative CHECK (quantity >= 0),
    ADD CONSTRAINT chk_books_price_positive CHECK (price > 0);

ALTER TABLE book_order
    ALTER COLUMN book_id SET NOT NULL,
    ADD COLUMN IF NOT EXISTS currency VARCHAR(10) NOT NULL DEFAULT 'usd',
    ADD COLUMN IF NOT EXISTS stripe_payment_intent_id VARCHAR(255) UNIQUE,
    ADD COLUMN IF NOT EXISTS idempotency_key VARCHAR(255) UNIQUE,
    ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ADD CONSTRAINT chk_book_order_quantity_positive CHECK (quantity > 0),
    ADD CONSTRAINT chk_book_order_total_positive CHECK (total_amount > 0);

CREATE INDEX IF NOT EXISTS idx_book_order_book_id ON book_order(book_id);
CREATE INDEX IF NOT EXISTS idx_book_order_payment_status ON book_order(payment_status);

CREATE TABLE IF NOT EXISTS stripe_webhook_events (
    event_id VARCHAR(255) PRIMARY KEY,
    event_type VARCHAR(100) NOT NULL,
    processed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
