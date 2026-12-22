# Book Order & Payment System (`bookingsystem`)

A guest-checkout book store backend built with **Go**, **Gin**, **PostgreSQL (`pgx/v5`)**, **Stripe** (card-only payments), and **Brevo SMTP** (`net/smtp`). Visitors can browse books and place orders directly without registering an account.

## Architecture

- `cmd/api/main.go`: Application entrypoint, dependency wiring, and graceful shutdown
- `internal/config`: `.env` and environment variable configuration loader
- `internal/database`: PostgreSQL `pgxpool` connection setup and health ping
- `internal/domain`: `Book`, `BookOrder`, `PaymentStatus`, domain errors, and repository interfaces
- `internal/repository`: PostgreSQL repositories with `FOR UPDATE` row locking and webhook idempotency
- `internal/service`: Book catalog logic, order/payment orchestration, and webhook handling
- `internal/http`: Gin router and handlers (`books`, `orders`, `webhooks`)
- `pkg/stripepkg`: Card-only Stripe `PaymentIntent` client and signed webhook verifier
- `pkg/email`: Standard-library `net/smtp` Brevo SMTP mailer (buyer receipt + owner notification)
- `migrations`: SQL schema and payment idempotency migrations (`golang-migrate`)
- `tests`: Unit tests and end-to-end Postgres + Gin HTTP integration tests

## Key Design Decisions

- **Guest Checkout:** No user registration or JWT auth required to browse books and place orders.
- **Minor Currency Units:** `books.price` and `book_order.total_amount` are stored as integers in minor units (e.g., `2500` = `25.00 USD`). Totals are always calculated server-side.
- **Card-Only Stripe Payments:** `PaymentIntent`s are restricted strictly to `payment_method_types: ["card"]`.
- **Atomic Stock Reservation:** `CreatePendingOrder` locks the `books` row with `SELECT ... FOR UPDATE`, verifies stock, deducts reserved quantity, and rolls back/restores stock if Stripe fails or a `payment_intent.payment_failed` / `canceled` webhook arrives.
- **Idempotency at Every Layer:**
  - `POST /api/v1/orders` honors the `Idempotency-Key` header (serialized via `pg_advisory_xact_lock`) and passes `order_id` as Stripe's idempotency key.
  - `POST /api/v1/webhooks/stripe` verifies `Stripe-Signature`, records `event_id` in `stripe_webhook_events` (`ON CONFLICT DO NOTHING`), and sends confirmation emails only on the first `pending -> completed` transition.

## Requirements

- Go `1.25+`
- PostgreSQL `16` (or Docker + Docker Compose)
- `golang-migrate` CLI (with `postgres` tag)
- Stripe CLI (optional, for local webhook forwarding)

## Configuration

Copy `.env.example` to `.env` and fill in your credentials:

```bash
cp .env.example .env
```

| Variable | Description | Default |
| --- | --- | --- |
| `PORT` | HTTP server port | `8080` |
| `ENVIRONMENT` | `development` or `production` | `development` |
| `DATABASE_URL` | PostgreSQL connection string | `postgres://postgres:password123@localhost:5432/book_ticket_db?sslmode=disable` |
| `STRIPE_SECRET_KEY` | Stripe test/live secret key (`sk_test_...`) | - |
| `STRIPE_WEBHOOK_SECRET` | Stripe webhook signing secret (`whsec_...`) | - |
| `STRIPE_CURRENCY` | ISO currency code (lowercase) | `usd` |
| `BREVO_SMTP_HOST` | Brevo SMTP relay host | `smtp-relay.brevo.com` |
| `BREVO_SMTP_PORT` | Brevo SMTP port | `587` |
| `BREVO_SMTP_USER` | Brevo SMTP login | - |
| `BREVO_SMTP_PASS` | Brevo SMTP password / key | - |
| `BREVO_SENDER_EMAIL` | Verified sender email in Brevo | - |
| `BREVO_SENDER_NAME` | Sender display name | `Book Store` |
| `OWNER_EMAIL` | Store owner email for paid order alerts | - |

## Getting Started

### 1. Start PostgreSQL
```bash
docker compose up -d
```

### 2. Run Database Migrations
```bash
migrate -database "postgres://postgres:password123@localhost:5432/book_ticket_db?sslmode=disable" -path ./migrations up
```

### 3. Run the Server
```bash
go run cmd/api/main.go
```

### 4. Forward Stripe Webhooks Locally (Optional)
```bash
stripe listen --forward-to localhost:8080/api/v1/webhooks/stripe
```

## API Endpoints

- `GET /health` — Service health check
- `POST /api/v1/books` — Create a book
- `GET /api/v1/books?search=&limit=20&offset=0` — List or search books
- `GET /api/v1/books/:id` — Get a single book by UUID
- `POST /api/v1/orders` — Create a pending order & card-only Stripe `PaymentIntent` (supports `Idempotency-Key` header)
- `GET /api/v1/orders/:id` — Get order & payment status by UUID
- `POST /api/v1/webhooks/stripe` — Stripe webhook receiver (`Stripe-Signature` verified)

### Example Requests

**Add a book ($25.00, 10 in stock):**
```bash
curl -X POST http://localhost:8080/api/v1/books \
  -H "Content-Type: application/json" \
  -d '{"title": "The Go Programming Language", "author": "Donovan & Kernighan", "price": 2500, "quantity": 10}'
```

**Place an order:**
```bash
curl -X POST http://localhost:8080/api/v1/orders \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: order-retry-001" \
  -d '{
    "book_id": "<BOOK_UUID>",
    "quantity": 2,
    "email": "buyer@example.com",
    "first_name": "Ada",
    "lastname": "Lovelace",
    "phone_number": "+2348000000000",
    "buyer_address": "10 Lekki Phase 1, Lagos"
  }'
```

## Running Tests

Make sure PostgreSQL (`docker compose up -d`) is running for the end-to-end integration test in `tests/integration_test.go`:

```bash
go test -count=1 -race -v ./tests/...
```
