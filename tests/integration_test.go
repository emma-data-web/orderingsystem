package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"bookingsystem/internal/config"
	"bookingsystem/internal/database"
	"bookingsystem/internal/domain"
	appHTTP "bookingsystem/internal/http"
	"bookingsystem/internal/http/handler"
	"bookingsystem/internal/repository"
	"bookingsystem/internal/service"
	"bookingsystem/pkg/stripepkg"
	"github.com/stripe/stripe-go/v78"
	"github.com/stripe/stripe-go/v78/webhook"
)

type stubStripeGateway struct {
	realWebhookVerifier *stripepkg.Client
	mu                  sync.Mutex
	counter             int
	intents             map[string]*stripe.PaymentIntent
}

func newStubStripeGateway(webhookSecret string) *stubStripeGateway {
	return &stubStripeGateway{
		realWebhookVerifier: stripepkg.NewClient("sk_test_stub", webhookSecret),
		intents:             make(map[string]*stripe.PaymentIntent),
	}
}

func (s *stubStripeGateway) CreateCardPaymentIntent(amountMinor int64, currency, _ string, _ string, _ map[string]string) (*stripe.PaymentIntent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counter++
	id := fmt.Sprintf("pi_int_%d_%d", time.Now().UnixNano(), s.counter)
	pi := &stripe.PaymentIntent{
		ID:           id,
		ClientSecret: id + "_secret_test",
		Amount:       amountMinor,
		Currency:     stripe.Currency(currency),
	}
	s.intents[id] = pi
	return pi, nil
}

func (s *stubStripeGateway) GetPaymentIntent(paymentIntentID string) (*stripe.PaymentIntent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pi, ok := s.intents[paymentIntentID]; ok {
		return pi, nil
	}
	return &stripe.PaymentIntent{ID: paymentIntentID, ClientSecret: paymentIntentID + "_secret_test"}, nil
}

func (s *stubStripeGateway) ConstructWebhookEvent(payload []byte, sigHeader string) (stripe.Event, error) {
	return s.realWebhookVerifier.ConstructWebhookEvent(payload, sigHeader)
}

type spyMailer struct {
	buyerCh chan string
	ownerCh chan string
}

func newSpyMailer() *spyMailer {
	return &spyMailer{
		buyerCh: make(chan string, 10),
		ownerCh: make(chan string, 10),
	}
}

func (m *spyMailer) SendBuyerOrderConfirmation(_ context.Context, order *domain.BookOrder, _ *domain.Book) error {
	m.buyerCh <- order.Email
	return nil
}

func (m *spyMailer) SendOwnerOrderNotification(_ context.Context, order *domain.BookOrder, _ *domain.Book) error {
	m.ownerCh <- order.OrderID
	return nil
}

func TestEndToEnd_RealPostgresAndGin(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://postgres:password123@localhost:5432/book_ticket_db?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := database.NewPostgresPool(ctx, &config.Config{
		DatabaseURL: dbURL,
		DBMaxConns:  5,
		DBMinConns:  1,
	})
	if err != nil {
		t.Skipf("skipping Postgres integration test (db unreachable): %v", err)
	}
	defer pool.Close()

	const webhookSecret = "whsec_integration_test_secret"
	bookRepo := repository.NewPostgresBookRepository(pool)
	orderRepo := repository.NewPostgresOrderRepository(pool)
	stripeStub := newStubStripeGateway(webhookSecret)
	mailer := newSpyMailer()

	bookSvc := service.NewBookService(bookRepo)
	orderSvc := service.NewOrderService(orderRepo, stripeStub, mailer, "usd")
	router := appHTTP.NewRouter(
		"test",
		handler.NewBookHandler(bookSvc),
		handler.NewOrderHandler(orderSvc),
		handler.NewWebhookHandler(orderSvc),
	)

	var createdBookIDs []string
	var createdEventIDs []string
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		for _, eid := range createdEventIDs {
			_, _ = pool.Exec(cleanCtx, "DELETE FROM stripe_webhook_events WHERE event_id = $1", eid)
		}
		for _, bid := range createdBookIDs {
			_, _ = pool.Exec(cleanCtx, "DELETE FROM books WHERE id = $1", bid)
		}
	})

	// 1. Create a book via HTTP POST /api/v1/books
	createBookBody := `{"title":"Integration Test Book","author":"Test Author","price":2500,"quantity":4}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/books", bytes.NewBufferString(createBookBody))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/books returned %d: %s", rec.Code, rec.Body.String())
	}

	var bookResp struct {
		Book domain.Book `json:"book"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bookResp); err != nil {
		t.Fatalf("failed to decode book response: %v", err)
	}
	createdBookIDs = append(createdBookIDs, bookResp.Book.ID)

	// 2. List & get book via HTTP
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/books?search=Integration+Test", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/books returned %d: %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/books/not-a-uuid", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for invalid book uuid, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Create order with Idempotency-Key and repeat it
	idemKey := fmt.Sprintf("idem-int-%d", time.Now().UnixNano())
	orderPayload := fmt.Sprintf(`{
		"book_id": "%s",
		"quantity": 2,
		"email": "buyer@test.com",
		"first_name": "Emeka",
		"lastname": "Obi",
		"phone_number": "+2348011111111",
		"buyer_address": "10 Lekki Phase 1, Lagos"
	}`, bookResp.Book.ID)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/orders", bytes.NewBufferString(orderPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idemKey)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/orders returned %d: %s", rec.Code, rec.Body.String())
	}

	var orderResp struct {
		Order        domain.BookOrder `json:"order"`
		Book         domain.Book      `json:"book"`
		ClientSecret string           `json:"client_secret"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &orderResp); err != nil {
		t.Fatalf("failed to decode order response: %v", err)
	}
	if orderResp.Order.TotalAmount != 5000 || orderResp.Book.Quantity != 2 || orderResp.ClientSecret == "" {
		t.Fatalf("unexpected order response: %+v", orderResp)
	}

	// Repeat with same Idempotency-Key -> same order_id, stock stays 2
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/orders", bytes.NewBufferString(orderPayload))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Idempotency-Key", idemKey)
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusCreated {
		t.Fatalf("idempotent retry returned %d: %s", rec2.Code, rec2.Body.String())
	}
	var orderResp2 struct {
		Order domain.BookOrder `json:"order"`
		Book  domain.Book      `json:"book"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &orderResp2)
	if orderResp2.Order.OrderID != orderResp.Order.OrderID || orderResp2.Book.Quantity != 2 {
		t.Fatalf("idempotency failed: first=%s second=%s qty=%d", orderResp.Order.OrderID, orderResp2.Order.OrderID, orderResp2.Book.Quantity)
	}

	// Insufficient stock check -> 409 Conflict
	tooManyPayload := fmt.Sprintf(`{
		"book_id": "%s",
		"quantity": 5,
		"email": "other@test.com",
		"first_name": "Tunde",
		"lastname": "Ade",
		"phone_number": "+2348022222222",
		"buyer_address": "5 Ikeja, Lagos"
	}`, bookResp.Book.ID)
	recStock := httptest.NewRecorder()
	reqStock := httptest.NewRequest(http.MethodPost, "/api/v1/orders", bytes.NewBufferString(tooManyPayload))
	reqStock.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recStock, reqStock)
	if recStock.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for insufficient stock, got %d: %s", recStock.Code, recStock.Body.String())
	}

	// 4. Signed Stripe payment_intent.succeeded webhook -> marks completed & sends both emails once
	evtID := fmt.Sprintf("evt_int_%d", time.Now().UnixNano())
	createdEventIDs = append(createdEventIDs, evtID)
	piRaw, _ := json.Marshal(stripe.PaymentIntent{
		ID:             orderResp.Order.StripePaymentIntentID,
		Amount:         5000,
		AmountReceived: 5000,
		Currency:       stripe.CurrencyUSD,
	})
	evtRaw, _ := json.Marshal(stripe.Event{
		ID:         evtID,
		Type:       "payment_intent.succeeded",
		APIVersion: "2024-06-20",
		Data:       &stripe.EventData{Raw: piRaw},
	})
	signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{
		Payload: evtRaw,
		Secret:  webhookSecret,
	})

	// Bad signature rejected with 400
	recBadSig := httptest.NewRecorder()
	reqBadSig := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/stripe", bytes.NewReader(signed.Payload))
	reqBadSig.Header.Set("Stripe-Signature", "t=1,v1=wrong")
	router.ServeHTTP(recBadSig, reqBadSig)
	if recBadSig.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad signature, got %d", recBadSig.Code)
	}

	// Valid signature succeeds
	recWh := httptest.NewRecorder()
	reqWh := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/stripe", bytes.NewReader(signed.Payload))
	reqWh.Header.Set("Stripe-Signature", signed.Header)
	router.ServeHTTP(recWh, reqWh)
	if recWh.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid webhook, got %d: %s", recWh.Code, recWh.Body.String())
	}

	// Verify order is now completed in Postgres
	recGet := httptest.NewRecorder()
	reqGet := httptest.NewRequest(http.MethodGet, "/api/v1/orders/"+orderResp.Order.OrderID, nil)
	router.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/orders/:id returned %d: %s", recGet.Code, recGet.Body.String())
	}
	var fetchedOrder struct {
		Order domain.BookOrder `json:"order"`
	}
	_ = json.Unmarshal(recGet.Body.Bytes(), &fetchedOrder)
	if fetchedOrder.Order.PaymentStatus != domain.PaymentStatusCompleted {
		t.Fatalf("expected order status completed, got %s", fetchedOrder.Order.PaymentStatus)
	}

	select {
	case <-mailer.buyerCh:
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for buyer email")
	}
	select {
	case <-mailer.ownerCh:
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for owner email")
	}

	// Replay same webhook -> 200 OK, NO duplicate emails
	recWhDup := httptest.NewRecorder()
	reqWhDup := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/stripe", bytes.NewReader(signed.Payload))
	reqWhDup.Header.Set("Stripe-Signature", signed.Header)
	router.ServeHTTP(recWhDup, reqWhDup)
	if recWhDup.Code != http.StatusOK {
		t.Fatalf("expected 200 on duplicate webhook, got %d", recWhDup.Code)
	}
	select {
	case extra := <-mailer.buyerCh:
		t.Fatalf("duplicate webhook sent extra buyer email: %s", extra)
	case <-time.After(100 * time.Millisecond):
	}
}
