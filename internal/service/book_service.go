package service

import (
	"context"
	"strings"

	"bookingsystem/internal/domain"
)

type BookService struct {
	bookRepo domain.BookRepository
}

func NewBookService(bookRepo domain.BookRepository) *BookService {
	return &BookService{bookRepo: bookRepo}
}

func (s *BookService) CreateBook(ctx context.Context, title, author string, price, quantity int) (*domain.Book, error) {
	if price <= 0 {
		return nil, domain.ErrInvalidPrice
	}
	if quantity < 0 {
		return nil, domain.ErrInvalidQuantity
	}

	book := &domain.Book{
		Title:    strings.TrimSpace(title),
		Author:   strings.TrimSpace(author),
		Price:    price,
		Quantity: quantity,
	}
	if err := s.bookRepo.Create(ctx, book); err != nil {
		return nil, err
	}
	return book, nil
}

func (s *BookService) GetBook(ctx context.Context, id string) (*domain.Book, error) {
	return s.bookRepo.GetByID(ctx, id)
}

func (s *BookService) ListBooks(ctx context.Context, search string, limit, offset int) ([]*domain.Book, error) {
	return s.bookRepo.List(ctx, search, limit, offset)
}
