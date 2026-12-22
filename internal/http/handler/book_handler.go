package handler

import (
	"errors"
	"net/http"
	"strconv"

	"bookingsystem/internal/domain"
	"bookingsystem/internal/service"
	"github.com/gin-gonic/gin"
)

type BookHandler struct {
	bookService *service.BookService
}

func NewBookHandler(bookService *service.BookService) *BookHandler {
	return &BookHandler{bookService: bookService}
}

type CreateBookRequest struct {
	Title    string `json:"title" binding:"required,max=100"`
	Author   string `json:"author" binding:"required,max=200"`
	Price    int    `json:"price" binding:"required,gt=0"` // price in minor units (e.g. cents)
	Quantity int    `json:"quantity" binding:"gte=0"`
}

func (h *BookHandler) CreateBook(c *gin.Context) {
	var req CreateBookRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid book payload: title, author, positive price, and non-negative quantity are required"})
		return
	}

	book, err := h.bookService.CreateBook(c.Request.Context(), req.Title, req.Author, req.Price, req.Quantity)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidPrice), errors.Is(err, domain.ErrInvalidQuantity):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create book"})
		}
		return
	}

	c.JSON(http.StatusCreated, gin.H{"book": book})
}

func (h *BookHandler) ListBooks(c *gin.Context) {
	search := c.Query("search")
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if err != nil || limit <= 0 {
		limit = 20
	}
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil || offset < 0 {
		offset = 0
	}

	books, err := h.bookService.ListBooks(c.Request.Context(), search, limit, offset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list books"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"books": books,
		"meta": gin.H{
			"count":  len(books),
			"limit":  limit,
			"offset": offset,
		},
	})
}

func (h *BookHandler) GetBook(c *gin.Context) {
	id := c.Param("id")
	book, err := h.bookService.GetBook(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, domain.ErrBookNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "book not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch book"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"book": book})
}
