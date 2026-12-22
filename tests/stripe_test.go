package tests

import (
	"testing"

	"bookingsystem/pkg/stripepkg"
	"github.com/stripe/stripe-go/v78/webhook"
)

func TestConstructWebhookEvent(t *testing.T) {
	const secret = "whsec_test_secret_123"
	client := stripepkg.NewClient("sk_test_123", secret)

	payload := []byte(`{"id":"evt_1","type":"payment_intent.succeeded","api_version":"2024-06-20","data":{"object":{"id":"pi_1","object":"payment_intent"}}}`)
	signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{
		Payload: payload,
		Secret:  secret,
	})

	event, err := client.ConstructWebhookEvent(signed.Payload, signed.Header)
	if err != nil {
		t.Fatalf("expected valid signed webhook to succeed, got: %v", err)
	}
	if event.ID != "evt_1" || event.Type != "payment_intent.succeeded" {
		t.Fatalf("unexpected event parsed: id=%s type=%s", event.ID, event.Type)
	}

	if _, err := client.ConstructWebhookEvent(signed.Payload, "t=1,v1=bad"); err == nil {
		t.Fatal("expected invalid signature to fail")
	}
	if _, err := client.ConstructWebhookEvent(signed.Payload, ""); err == nil {
		t.Fatal("expected missing signature header to fail")
	}
}
