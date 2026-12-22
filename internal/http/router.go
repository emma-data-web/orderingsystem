package http

import (
	"net/http"

	"bookingsystem/internal/http/handler"
	"github.com/gin-gonic/gin"
)

func NewRouter(
	environment string,
	bookH *handler.BookHandler,
	orderH *handler.OrderHandler,
	webhookH *handler.WebhookHandler,
) *gin.Engine {
	if environment == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.Use(gin.Logger())
	r.Use(gin.Recovery())

	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":  "healthy",
			"service": "bookingsystem",
		})
	})

	api := r.Group("/api/v1")
	{
		books := api.Group("/books")
		{
			books.POST("", bookH.CreateBook)
			books.GET("", bookH.ListBooks)
			books.GET("/:id", bookH.GetBook)
		}

		orders := api.Group("/orders")
		{
			orders.POST("", orderH.CreateOrder)
			orders.GET("/:id", orderH.GetOrder)
		}

		webhooks := api.Group("/webhooks")
		{
			webhooks.POST("/stripe", webhookH.HandleStripe)
		}
	}

	return r
}
