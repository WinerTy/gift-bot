package wish

import "context"

type Repository interface {
	Create(ctx context.Context, obj *Model) error
	Update(ctx context.Context, obj *Model) error
	GetByID(ctx context.Context, id uint) (*Model, error)
	GetByIDs(ctx context.Context, ids []uint) ([]Model, error)
	ListByCreator(ctx context.Context, creatorID uint) ([]Model, error)
	ListPublicExcludingCreator(ctx context.Context, excludeCreatorID uint) ([]Model, error)
	ListShared(ctx context.Context) ([]Model, error)
}
