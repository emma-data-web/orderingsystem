package handler

import (
	"errors"
	"log"
	"net/http"

	"bookingsystem/internal/domain"
	"bookingsystem/internal/service"
	"github.com/gin-gonic/gin"
)

type OrderHandler struct {
	orderService *service.OrderService
}

func NewOrderHandler(orderService *service.OrderService) *OrderHandler {
	return &OrderHandler{orderService: orderService}
}

type CreateOrderRequest struct {
	BookID       string `json:"book_id" binding:"required,uuid"`
	Quantity     int    `json:"quantity" binding:"required,min=1"`
	Email        string `json:"email" binding:"required,email"`
	FirstName    string `json:"first_name" binding:"required,max=255"`
	LastName     string `json:"lastname" binding:"required,max=255"`
	PhoneNumber  string `json:"phone_number" binding:"required,max=20"`
	BuyerAddress string `json:"buyer_address" binding:"required,max=255"`
}

func (h *OrderHandler) CreateOrder(c *gin.Context) {
	var req CreateOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid order payload: valid book_id (uuid), quantity (>=1), email, and buyer details are required"})
		return
	}

	res, err := h.orderService.CreateOrder(c.Request.Context(), service.CreateOrderInput{
		BookID:         req.BookID,
		Quantity:       req.Quantity,
		Email:          req.Email,
		FirstName:      req.FirstName,
		LastName:       req.LastName,
		PhoneNumber:    req.PhoneNumber,
		BuyerAddress:   req.BuyerAddress,
		IdempotencyKey: c.GetHeader("Idempotency-Key"),
	})
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrBookNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "book not found"})
		case errors.Is(err, domain.ErrInsufficientStock):
			c.JSON(http.StatusConflict, gin.H{"error": "insufficient stock for requested quantity"})
		case errors.Is(err, domain.ErrIdempotencyConflict):
			c.JSON(http.StatusConflict, gin.H{"error": "idempotency key already used for a different order"})
		case errors.Is(err, domain.ErrInvalidQuantity):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			log.Printf("create order error: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create order"})
		}
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"order":         res.Order,
		"book":          res.Book,
		"client_secret": res.ClientSecret,
	})
}

func (h *OrderHandler) GetOrder(c *gin.Context) {
	orderID := c.Param("id")
	order, err := h.orderService.GetOrder(c.Request.Context(), orderID)
	if err != nil {
		if errors.Is(err, domain.ErrOrderNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "order not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch order"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"order": order})
}
