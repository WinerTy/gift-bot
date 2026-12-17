package saving

import (
	"context"
	"giftBot/internal/domain/money"
)

type Repository interface {
	Create(ctx context.Context, obj *Model) error
	Update(ctx context.Context, obj *Model) error
	GetByID(ctx context.Context, id uint) (*Model, error)
	GetCurrentPersonal(ctx context.Context, wishID uint, ownerID uint) (*Model, error)
	GetCurrentShared(ctx context.Context, wishID uint) (*Model, error)
	ListActiveForProfile(ctx context.Context, profileID uint) ([]Model, error)
	ApplyDelta(ctx context.Context, savingID uint, actorProfileID uint, delta money.Money) (*Model, error)
	ListContributions(ctx context.Context, savingID uint) ([]Contribution, error)
}
