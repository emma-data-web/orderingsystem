package tests

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"bookingsystem/internal/domain"
	"bookingsystem/internal/service"
	"github.com/stripe/stripe-go/v78"
)

type fakeOrderRepo struct {
	mu                  sync.Mutex
	ordersByID          map[string]*domain.BookOrder
	ordersByIdempotency map[string]*domain.BookOrder
	ordersByPI          map[string]*domain.BookOrder
	booksByID           map[string]*domain.Book
	seenEvents          map[string]bool
	canceledOrderIDs    []string
	failedPICalls       int
}

func newFakeOrderRepo() *fakeOrderRepo {
	return &fakeOrderRepo{
		ordersByID:          make(map[string]*domain.BookOrder),
		ordersByIdempotency: make(map[string]*domain.BookOrder),
		ordersByPI:          make(map[string]*domain.BookOrder),
		booksByID: map[string]*domain.Book{
			"book-1": {ID: "book-1", Title: "The Go Programming Language", Author: "Donovan & Kernighan", Price: 3500, Quantity: 5},
		},
		seenEvents: make(map[string]bool),
	}
}

func (f *fakeOrderRepo) CreatePendingOrder(_ context.Context, order *domain.BookOrder) (*domain.BookOrder, *domain.Book, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if order.IdempotencyKey != "" {
		if existing, ok := f.ordersByIdempotency[order.IdempotencyKey]; ok {
			b := *f.booksByID[existing.BookID]
			copyOrder := *existing
			return &copyOrder, &b, true, nil
		}
	}

	b, ok := f.booksByID[order.BookID]
	if !ok {
		return nil, nil, false, domain.ErrBookNotFound
	}
	if b.Quantity < order.Quantity {
		return nil, nil, false, domain.ErrInsufficientStock
	}

	b.Quantity -= order.Quantity
	created := *order
	created.OrderID = "order-123"
	created.TotalAmount = b.Price * order.Quantity
	created.PaymentStatus = domain.PaymentStatusPending

	f.ordersByID[created.OrderID] = &created
	if created.IdempotencyKey != "" {
		f.ordersByIdempotency[created.IdempotencyKey] = &created
	}

	copyOrder := created
	bookCopy := *b
	return &copyOrder, &bookCopy, false, nil
}

func (f *fakeOrderRepo) AttachPaymentIntent(_ context.Context, orderID, piID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.ordersByID[orderID]
	if !ok {
		return domain.ErrOrderNotFound
	}
	o.StripePaymentIntentID = piID
	f.ordersByPI[piID] = o
	return nil
}

func (f *fakeOrderRepo) CancelPendingOrderAndRestoreStock(_ context.Context, orderID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceledOrderIDs = append(f.canceledOrderIDs, orderID)
	o, ok := f.ordersByID[orderID]
	if !ok {
		return domain.ErrOrderNotFound
	}
	if o.PaymentStatus == domain.PaymentStatusPending {
		o.PaymentStatus = domain.PaymentStatusFailed
		f.booksByID[o.BookID].Quantity += o.Quantity
	}
	return nil
}

func (f *fakeOrderRepo) GetByID(_ context.Context, orderID string) (*domain.BookOrder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.ordersByID[orderID]
	if !ok {
		return nil, domain.ErrOrderNotFound
	}
	copyOrder := *o
	return &copyOrder, nil
}

func (f *fakeOrderRepo) ProcessPaymentSucceeded(_ context.Context, eventID, piID string, amountReceived int64, currency string) (*domain.OrderCompletionResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.seenEvents[eventID] {
		return &domain.OrderCompletionResult{Transitioned: false}, domain.ErrDuplicateWebhookEvent
	}
	f.seenEvents[eventID] = true

	o, ok := f.ordersByPI[piID]
	if !ok {
		return nil, domain.ErrOrderNotFound
	}
	b := *f.booksByID[o.BookID]
	if o.PaymentStatus == domain.PaymentStatusCompleted {
		copyOrder := *o
		return &domain.OrderCompletionResult{Order: &copyOrder, Book: &b, Transitioned: false}, nil
	}
	if amountReceived != int64(o.TotalAmount) || currency != o.Currency {
		return nil, domain.ErrPaymentAmountMismatch
	}
	o.PaymentStatus = domain.PaymentStatusCompleted
	copyOrder := *o
	return &domain.OrderCompletionResult{Order: &copyOrder, Book: &b, Transitioned: true}, nil
}

func (f *fakeOrderRepo) ProcessPaymentFailed(_ context.Context, eventID, piID string, targetStatus domain.PaymentStatus) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.seenEvents[eventID] {
		return false, domain.ErrDuplicateWebhookEvent
	}
	f.seenEvents[eventID] = true
	f.failedPICalls++
	o, ok := f.ordersByPI[piID]
	if !ok {
		return false, domain.ErrOrderNotFound
	}
	if o.PaymentStatus != domain.PaymentStatusPending {
		return false, nil
	}
	o.PaymentStatus = targetStatus
	f.booksByID[o.BookID].Quantity += o.Quantity
	return true, nil
}

type fakeStripeClient struct {
	createCalls int
	getCalls    int
	createErr   error
}

func (s *fakeStripeClient) CreateCardPaymentIntent(amountMinor int64, currency, _ string, _ string, _ map[string]string) (*stripe.PaymentIntent, error) {
	s.createCalls++
	if s.createErr != nil {
		return nil, s.createErr
	}
	return &stripe.PaymentIntent{
		ID:           "pi_test_123",
		ClientSecret: "pi_test_123_secret_abc",
		Amount:       amountMinor,
		Currency:     stripe.Currency(currency),
	}, nil
}

func (s *fakeStripeClient) GetPaymentIntent(piID string) (*stripe.PaymentIntent, error) {
	s.getCalls++
	return &stripe.PaymentIntent{
		ID:           piID,
		ClientSecret: piID + "_secret_abc",
	}, nil
}

func (s *fakeStripeClient) ConstructWebhookEvent(payload []byte, _ string) (stripe.Event, error) {
	var ev stripe.Event
	if err := json.Unmarshal(payload, &ev); err != nil {
		return stripe.Event{}, err
	}
	return ev, nil
}

type fakeMailer struct {
	buyerCh chan string
	ownerCh chan string
}

func newFakeMailer() *fakeMailer {
	return &fakeMailer{
		buyerCh: make(chan string, 10),
		ownerCh: make(chan string, 10),
	}
}

func (m *fakeMailer) SendBuyerOrderConfirmation(_ context.Context, order *domain.BookOrder, _ *domain.Book) error {
	m.buyerCh <- order.Email
	return nil
}

func (m *fakeMailer) SendOwnerOrderNotification(_ context.Context, order *domain.BookOrder, _ *domain.Book) error {
	m.ownerCh <- order.OrderID
	return nil
}

func TestCreateOrder_IdempotencyAndStockCompensation(t *testing.T) {
	repo := newFakeOrderRepo()
	stripeCli := &fakeStripeClient{}
	mailer := newFakeMailer()
	svc := service.NewOrderService(repo, stripeCli, mailer, "usd")

	input := service.CreateOrderInput{
		BookID:         "book-1",
		Quantity:       2,
		Email:          "buyer@example.com",
		FirstName:      "Ada",
		LastName:       "Lovelace",
		PhoneNumber:    "+2348000000000",
		BuyerAddress:   "12 Lagos Way",
		IdempotencyKey: "idem-key-1",
	}

	first, err := svc.CreateOrder(context.Background(), input)
	if err != nil {
		t.Fatalf("first CreateOrder failed: %v", err)
	}
	if first.ClientSecret != "pi_test_123_secret_abc" {
		t.Fatalf("unexpected client secret: %s", first.ClientSecret)
	}
	if first.Order.TotalAmount != 7000 {
		t.Fatalf("expected server-computed total 7000, got %d", first.Order.TotalAmount)
	}

	// Repeating with the same Idempotency-Key must reuse the order without creating a second PaymentIntent or deducting more stock.
	second, err := svc.CreateOrder(context.Background(), input)
	if err != nil {
		t.Fatalf("second CreateOrder failed: %v", err)
	}
	if second.Order.OrderID != first.Order.OrderID {
		t.Fatalf("expected reused order ID %s, got %s", first.Order.OrderID, second.Order.OrderID)
	}
	if stripeCli.createCalls != 1 || stripeCli.getCalls != 1 {
		t.Fatalf("expected 1 create and 1 get call, got create=%d get=%d", stripeCli.createCalls, stripeCli.getCalls)
	}
	if repo.booksByID["book-1"].Quantity != 3 {
		t.Fatalf("expected remaining stock 3, got %d", repo.booksByID["book-1"].Quantity)
	}

	// If Stripe PaymentIntent creation fails, reserved stock must be restored immediately.
	stripeCli.createErr = errors.New("stripe down")
	_, err = svc.CreateOrder(context.Background(), service.CreateOrderInput{
		BookID:       "book-1",
		Quantity:     1,
		Email:        "other@example.com",
		FirstName:    "Grace",
		LastName:     "Hopper",
		PhoneNumber:  "+2348000000001",
		BuyerAddress: "15 Abuja St",
	})
	if err == nil {
		t.Fatal("expected error when Stripe fails")
	}
	if repo.booksByID["book-1"].Quantity != 3 {
		t.Fatalf("expected stock restored to 3 after Stripe failure, got %d", repo.booksByID["book-1"].Quantity)
	}
}

func TestHandleStripeWebhook_CompletesOnceAndRestoresOnFailure(t *testing.T) {
	repo := newFakeOrderRepo()
	stripeCli := &fakeStripeClient{}
	mailer := newFakeMailer()
	svc := service.NewOrderService(repo, stripeCli, mailer, "usd")

	_, err := svc.CreateOrder(context.Background(), service.CreateOrderInput{
		BookID:       "book-1",
		Quantity:     2,
		Email:        "buyer@example.com",
		FirstName:    "Ada",
		LastName:     "Lovelace",
		PhoneNumber:  "+2348000000000",
		BuyerAddress: "12 Lagos Way",
	})
	if err != nil {
		t.Fatalf("CreateOrder failed: %v", err)
	}

	piBytes, _ := json.Marshal(stripe.PaymentIntent{
		ID:             "pi_test_123",
		Amount:         7000,
		AmountReceived: 7000,
		Currency:       stripe.CurrencyUSD,
	})
	eventBytes, _ := json.Marshal(stripe.Event{
		ID:   "evt_success_1",
		Type: "payment_intent.succeeded",
		Data: &stripe.EventData{Raw: piBytes},
	})

	if err := svc.HandleStripeWebhook(context.Background(), eventBytes, "sig"); err != nil {
		t.Fatalf("HandleStripeWebhook failed: %v", err)
	}

	select {
	case got := <-mailer.buyerCh:
		if got != "buyer@example.com" {
			t.Fatalf("unexpected buyer email recipient: %s", got)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for buyer confirmation email")
	}

	select {
	case got := <-mailer.ownerCh:
		if got != "order-123" {
			t.Fatalf("unexpected owner notification order ID: %s", got)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for owner notification email")
	}

	// Duplicate webhook delivery must be ignored idempotently without sending extra emails.
	if err := svc.HandleStripeWebhook(context.Background(), eventBytes, "sig"); err != nil {
		t.Fatalf("duplicate HandleStripeWebhook returned error: %v", err)
	}
	select {
	case extra := <-mailer.buyerCh:
		t.Fatalf("unexpected duplicate buyer email sent: %s", extra)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestHandleStripeWebhook_PaymentFailedRestoresStockOnce(t *testing.T) {
	repo := newFakeOrderRepo()
	stripeCli := &fakeStripeClient{}
	mailer := newFakeMailer()
	svc := service.NewOrderService(repo, stripeCli, mailer, "usd")

	_, err := svc.CreateOrder(context.Background(), service.CreateOrderInput{
		BookID:       "book-1",
		Quantity:     2,
		Email:        "buyer@example.com",
		FirstName:    "Ada",
		LastName:     "Lovelace",
		PhoneNumber:  "+2348000000000",
		BuyerAddress: "12 Lagos Way",
	})
	if err != nil {
		t.Fatalf("CreateOrder failed: %v", err)
	}
	if repo.booksByID["book-1"].Quantity != 3 {
		t.Fatalf("expected stock reserved down to 3, got %d", repo.booksByID["book-1"].Quantity)
	}

	piBytes, _ := json.Marshal(stripe.PaymentIntent{
		ID:       "pi_test_123",
		Amount:   7000,
		Currency: stripe.CurrencyUSD,
	})
	failEventBytes, _ := json.Marshal(stripe.Event{
		ID:   "evt_fail_1",
		Type: "payment_intent.payment_failed",
		Data: &stripe.EventData{Raw: piBytes},
	})

	if err := svc.HandleStripeWebhook(context.Background(), failEventBytes, "sig"); err != nil {
		t.Fatalf("HandleStripeWebhook failed: %v", err)
	}
	if repo.booksByID["book-1"].Quantity != 5 {
		t.Fatalf("expected stock restored to 5, got %d", repo.booksByID["book-1"].Quantity)
	}

	// Duplicate failed webhook must be a no-op and never double-restore stock.
	if err := svc.HandleStripeWebhook(context.Background(), failEventBytes, "sig"); err != nil {
		t.Fatalf("duplicate failure webhook failed: %v", err)
	}
	if repo.booksByID["book-1"].Quantity != 5 {
		t.Fatalf("expected stock to remain 5 after duplicate webhook, got %d", repo.booksByID["book-1"].Quantity)
	}
}
