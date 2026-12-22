package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"bookingsystem/internal/domain"
	"github.com/stripe/stripe-go/v78"
)

type StripeClient interface {
	CreateCardPaymentIntent(amountMinor int64, currency, customerEmail, idempotencyKey string, metadata map[string]string) (*stripe.PaymentIntent, error)
	GetPaymentIntent(paymentIntentID string) (*stripe.PaymentIntent, error)
	ConstructWebhookEvent(payload []byte, sigHeader string) (stripe.Event, error)
}

type OrderMailer interface {
	SendBuyerOrderConfirmation(ctx context.Context, order *domain.BookOrder, book *domain.Book) error
	SendOwnerOrderNotification(ctx context.Context, order *domain.BookOrder, book *domain.Book) error
}

type OrderService struct {
	orderRepo domain.OrderRepository
	stripeCli StripeClient
	mailer    OrderMailer
	currency  string
}

func NewOrderService(
	orderRepo domain.OrderRepository,
	stripeCli StripeClient,
	mailer OrderMailer,
	currency string,
) *OrderService {
	if currency == "" {
		currency = "usd"
	}
	return &OrderService{
		orderRepo: orderRepo,
		stripeCli: stripeCli,
		mailer:    mailer,
		currency:  strings.ToLower(currency),
	}
}

type CreateOrderInput struct {
	BookID         string
	Quantity       int
	Email          string
	FirstName      string
	LastName       string
	PhoneNumber    string
	BuyerAddress   string
	IdempotencyKey string
}

type CreateOrderResult struct {
	Order        *domain.BookOrder `json:"order"`
	Book         *domain.Book      `json:"book"`
	ClientSecret string            `json:"client_secret"`
}

func (s *OrderService) CreateOrder(ctx context.Context, input CreateOrderInput) (*CreateOrderResult, error) {
	if input.Quantity <= 0 {
		return nil, domain.ErrInvalidQuantity
	}

	pendingOrder := &domain.BookOrder{
		BookID:         strings.TrimSpace(input.BookID),
		Quantity:       input.Quantity,
		Currency:       s.currency,
		IdempotencyKey: strings.TrimSpace(input.IdempotencyKey),
		Email:          strings.TrimSpace(input.Email),
		FirstName:      strings.TrimSpace(input.FirstName),
		LastName:       strings.TrimSpace(input.LastName),
		PhoneNumber:    strings.TrimSpace(input.PhoneNumber),
		BuyerAddress:   strings.TrimSpace(input.BuyerAddress),
	}

	order, book, reused, err := s.orderRepo.CreatePendingOrder(ctx, pendingOrder)
	if err != nil {
		return nil, err
	}

	if reused && order.StripePaymentIntentID != "" {
		pi, err := s.stripeCli.GetPaymentIntent(order.StripePaymentIntentID)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch existing payment intent: %w", err)
		}
		return &CreateOrderResult{
			Order:        order,
			Book:         book,
			ClientSecret: pi.ClientSecret,
		}, nil
	}

	metadata := map[string]string{
		"order_id":   order.OrderID,
		"book_id":    order.BookID,
		"book_title": book.Title,
		"buyer":      order.Email,
	}

	pi, err := s.stripeCli.CreateCardPaymentIntent(
		int64(order.TotalAmount),
		order.Currency,
		order.Email,
		order.OrderID,
		metadata,
	)
	if err != nil {
		s.compensateFailedOrder(order.OrderID)
		return nil, err
	}

	if err := s.orderRepo.AttachPaymentIntent(ctx, order.OrderID, pi.ID); err != nil {
		s.compensateFailedOrder(order.OrderID)
		return nil, err
	}
	order.StripePaymentIntentID = pi.ID

	return &CreateOrderResult{
		Order:        order,
		Book:         book,
		ClientSecret: pi.ClientSecret,
	}, nil
}

func (s *OrderService) GetOrder(ctx context.Context, orderID string) (*domain.BookOrder, error) {
	return s.orderRepo.GetByID(ctx, orderID)
}

func (s *OrderService) HandleStripeWebhook(ctx context.Context, payload []byte, sigHeader string) error {
	event, err := s.stripeCli.ConstructWebhookEvent(payload, sigHeader)
	if err != nil {
		return err
	}

	switch event.Type {
	case "payment_intent.succeeded":
		var pi stripe.PaymentIntent
		if err := json.Unmarshal(event.Data.Raw, &pi); err != nil {
			return fmt.Errorf("failed to unmarshal payment_intent.succeeded: %w", err)
		}

		amountReceived := pi.AmountReceived
		if amountReceived == 0 {
			amountReceived = pi.Amount
		}

		res, err := s.orderRepo.ProcessPaymentSucceeded(ctx, event.ID, pi.ID, amountReceived, string(pi.Currency))
		if err != nil {
			if errors.Is(err, domain.ErrDuplicateWebhookEvent) {
				log.Printf("stripe webhook skipped (already processed): event=%s pi=%s", event.ID, pi.ID)
				return nil
			}
			if errors.Is(err, domain.ErrOrderNotFound) {
				log.Printf("stripe webhook ignored (order not found): event=%s pi=%s", event.ID, pi.ID)
				return nil
			}
			return err
		}

		if res.Transitioned && s.mailer != nil {
			s.dispatchCompletionEmails(res.Order, res.Book)
		}
		return nil

	case "payment_intent.payment_failed":
		return s.handlePaymentFailureEvent(ctx, event, domain.PaymentStatusFailed)

	case "payment_intent.canceled":
		return s.handlePaymentFailureEvent(ctx, event, domain.PaymentStatusCanceled)

	default:
		return nil
	}
}

func (s *OrderService) handlePaymentFailureEvent(ctx context.Context, event stripe.Event, targetStatus domain.PaymentStatus) error {
	var pi stripe.PaymentIntent
	if err := json.Unmarshal(event.Data.Raw, &pi); err != nil {
		return fmt.Errorf("failed to unmarshal %s: %w", event.Type, err)
	}

	restored, err := s.orderRepo.ProcessPaymentFailed(ctx, event.ID, pi.ID, targetStatus)
	if err != nil {
		if errors.Is(err, domain.ErrDuplicateWebhookEvent) {
			log.Printf("stripe webhook skipped (already processed): event=%s pi=%s", event.ID, pi.ID)
			return nil
		}
		if errors.Is(err, domain.ErrOrderNotFound) {
			log.Printf("stripe webhook ignored (order not found): event=%s pi=%s", event.ID, pi.ID)
			return nil
		}
		return err
	}

	if restored {
		log.Printf("order marked %s and stock restored: pi=%s", targetStatus, pi.ID)
	}
	return nil
}

func (s *OrderService) compensateFailedOrder(orderID string) {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.orderRepo.CancelPendingOrderAndRestoreStock(cleanupCtx, orderID); err != nil {
		log.Printf("failed to compensate pending order %s: %v", orderID, err)
	}
}

func (s *OrderService) dispatchCompletionEmails(order *domain.BookOrder, book *domain.Book) {
	orderCopy := *order
	bookCopy := *book

	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("recovered panic while sending order emails for %s: %v", orderCopy.OrderID, r)
			}
		}()

		mailCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		if err := s.mailer.SendBuyerOrderConfirmation(mailCtx, &orderCopy, &bookCopy); err != nil {
			log.Printf("failed to send buyer confirmation email for order %s: %v", orderCopy.OrderID, err)
		}
		if err := s.mailer.SendOwnerOrderNotification(mailCtx, &orderCopy, &bookCopy); err != nil {
			log.Printf("failed to send owner notification email for order %s: %v", orderCopy.OrderID, err)
		}
	}()
}
