package handler

import (
	"errors"
	"io"
	"log"
	"net/http"

	"bookingsystem/internal/domain"
	"bookingsystem/internal/service"
	"github.com/gin-gonic/gin"
)

type WebhookHandler struct {
	orderService *service.OrderService
}

func NewWebhookHandler(orderService *service.OrderService) *WebhookHandler {
	return &WebhookHandler{orderService: orderService}
}

func (h *WebhookHandler) HandleStripe(c *gin.Context) {
	const maxBodyBytes = int64(65536)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)

	payload, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read webhook payload"})
		return
	}

	sigHeader := c.GetHeader("Stripe-Signature")
	if err := h.orderService.HandleStripeWebhook(c.Request.Context(), payload, sigHeader); err != nil {
		if errors.Is(err, domain.ErrPaymentAmountMismatch) {
			log.Printf("stripe webhook amount mismatch: %v", err)
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		log.Printf("stripe webhook error: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid webhook event"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"received": true})
}
