DROP TABLE IF EXISTS stripe_webhook_events;

DROP INDEX IF EXISTS idx_book_order_payment_status;
DROP INDEX IF EXISTS idx_book_order_book_id;

ALTER TABLE book_order
    DROP CONSTRAINT IF EXISTS chk_book_order_total_positive,
    DROP CONSTRAINT IF EXISTS chk_book_order_quantity_positive,
    DROP COLUMN IF EXISTS updated_at,
    DROP COLUMN IF EXISTS idempotency_key,
    DROP COLUMN IF EXISTS stripe_payment_intent_id,
    DROP COLUMN IF EXISTS currency,
    ALTER COLUMN book_id DROP NOT NULL;

ALTER TABLE books
    DROP CONSTRAINT IF EXISTS chk_books_price_positive,
    DROP CONSTRAINT IF EXISTS chk_books_quantity_non_negative,
    DROP COLUMN IF EXISTS created_at;
