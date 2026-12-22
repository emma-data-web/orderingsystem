package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"bookingsystem/internal/config"
	"bookingsystem/internal/database"
	appHTTP "bookingsystem/internal/http"
	"bookingsystem/internal/http/handler"
	"bookingsystem/internal/repository"
	"bookingsystem/internal/service"
	"bookingsystem/pkg/email"
	"bookingsystem/pkg/stripepkg"
)

func main() {
	cfg := config.Load()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := database.NewPostgresPool(ctx, cfg)
	if err != nil {
		log.Fatalf("failed to connect to postgres: %v", err)
	}
	defer pool.Close()

	bookRepo := repository.NewPostgresBookRepository(pool)
	orderRepo := repository.NewPostgresOrderRepository(pool)

	stripeCli := stripepkg.NewClient(cfg.StripeSecretKey, cfg.StripeWebhookSecret)
	mailer := email.NewBrevoSMTPMailer(
		cfg.BrevoSMTPHost,
		cfg.BrevoSMTPPort,
		cfg.BrevoSMTPUser,
		cfg.BrevoSMTPPass,
		cfg.BrevoSenderEmail,
		cfg.BrevoSenderName,
		cfg.OwnerEmail,
	)

	bookService := service.NewBookService(bookRepo)
	orderService := service.NewOrderService(orderRepo, stripeCli, mailer, cfg.StripeCurrency)

	bookHandler := handler.NewBookHandler(bookService)
	orderHandler := handler.NewOrderHandler(orderService)
	webhookHandler := handler.NewWebhookHandler(orderService)

	router := appHTTP.NewRouter(cfg.Environment, bookHandler, orderHandler, webhookHandler)

	srv := &http.Server{
		Addr:         fmt.Sprintf(":%s", cfg.Port),
		Handler:      router,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		log.Printf("bookingsystem server listening on :%s", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server failed: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("shutting down bookingsystem server...")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Fatalf("server forced to shutdown: %v", err)
	}
	log.Println("server stopped cleanly")
}
