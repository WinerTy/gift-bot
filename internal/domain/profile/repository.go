package profile

import "context"

type Repository interface {
	Create(ctx context.Context, obj *Model) error
	GetByID(ctx context.Context, id uint) (*Model, error)
	GetByTelegramID(ctx context.Context, telegramID int64) (*Model, error)
}
