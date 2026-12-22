package stripepkg

import (
	"errors"
	"fmt"
	"strings"

	"github.com/stripe/stripe-go/v78"
	"github.com/stripe/stripe-go/v78/client"
	"github.com/stripe/stripe-go/v78/webhook"
)

type Client struct {
	api           *client.API
	secretKey     string
	webhookSecret string
}

func NewClient(secretKey, webhookSecret string) *Client {
	api := &client.API{}
	if secretKey != "" {
		api.Init(secretKey, nil)
	}
	return &Client{
		api:           api,
		secretKey:     secretKey,
		webhookSecret: webhookSecret,
	}
}

// CreateCardPaymentIntent creates a Stripe PaymentIntent restricted strictly to card payments
// and attaches an idempotency key so retries never create duplicate charges.
func (c *Client) CreateCardPaymentIntent(
	amountMinor int64,
	currency string,
	customerEmail string,
	idempotencyKey string,
	metadata map[string]string,
) (*stripe.PaymentIntent, error) {
	if strings.TrimSpace(c.secretKey) == "" {
		return nil, errors.New("stripe secret key is not configured")
	}
	if amountMinor <= 0 {
		return nil, errors.New("payment amount must be greater than zero")
	}

	params := &stripe.PaymentIntentParams{
		Amount:             stripe.Int64(amountMinor),
		Currency:           stripe.String(strings.ToLower(strings.TrimSpace(currency))),
		PaymentMethodTypes: stripe.StringSlice([]string{"card"}),
		ReceiptEmail:       stripe.String(customerEmail),
	}

	if idempotencyKey != "" {
		params.SetIdempotencyKey(idempotencyKey)
	}
	for k, v := range metadata {
		params.AddMetadata(k, v)
	}

	pi, err := c.api.PaymentIntents.New(params)
	if err != nil {
		return nil, fmt.Errorf("failed to create Stripe card payment intent: %w", err)
	}
	return pi, nil
}

func (c *Client) GetPaymentIntent(paymentIntentID string) (*stripe.PaymentIntent, error) {
	if strings.TrimSpace(c.secretKey) == "" {
		return nil, errors.New("stripe secret key is not configured")
	}
	pi, err := c.api.PaymentIntents.Get(paymentIntentID, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve Stripe payment intent: %w", err)
	}
	return pi, nil
}

func (c *Client) ConstructWebhookEvent(payload []byte, sigHeader string) (stripe.Event, error) {
	if strings.TrimSpace(c.webhookSecret) == "" {
		return stripe.Event{}, errors.New("stripe webhook secret is not configured")
	}
	if strings.TrimSpace(sigHeader) == "" {
		return stripe.Event{}, errors.New("missing Stripe-Signature header")
	}

	event, err := webhook.ConstructEventWithOptions(payload, sigHeader, c.webhookSecret, webhook.ConstructEventOptions{
		IgnoreAPIVersionMismatch: true,
	})
	if err != nil {
		return stripe.Event{}, fmt.Errorf("invalid stripe webhook signature: %w", err)
	}
	return event, nil
}
