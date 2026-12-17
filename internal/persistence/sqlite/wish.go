package sqlite

import (
	"context"
	"giftBot/internal/domain/wish"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

type WishRepository struct {
	*BaseRepository[wish.Model]
}

func NewWishRepository(db *gorm.DB, logger *zap.Logger) wish.Repository {
	return &WishRepository{
		BaseRepository: NewBaseRepository[wish.Model](db, logger),
	}
}

func (r *WishRepository) ListByCreator(ctx context.Context, creatorID uint) ([]wish.Model, error) {
	var items []wish.Model
	err := r.db.WithContext(ctx).
		Where("created_by = ? AND type != ?", creatorID, wish.Inactive).
		Order("is_priority DESC, id DESC").
		Find(&items).Error
	if err != nil {
		r.logger.Error("failed to list wishes by creator", zap.Uint("creator_id", creatorID), zap.Error(err))
		return nil, err
	}
	return items, nil
}

func (r *WishRepository) ListPublicExcludingCreator(ctx context.Context, excludeCreatorID uint) ([]wish.Model, error) {
	var items []wish.Model
	err := r.db.WithContext(ctx).
		Where("created_by != ? AND type = ?", excludeCreatorID, wish.Public).
		Order("id DESC").
		Find(&items).Error
	if err != nil {
		r.logger.Error("failed to list partner public wishes", zap.Uint("exclude_creator_id", excludeCreatorID), zap.Error(err))
		return nil, err
	}
	return items, nil
}

func (r *WishRepository) ListShared(ctx context.Context) ([]wish.Model, error) {
	var items []wish.Model
	err := r.db.WithContext(ctx).
		Where("type = ?", wish.Shared).
		Order("is_priority DESC, id DESC").
		Find(&items).Error
	if err != nil {
		r.logger.Error("failed to list shared wishes", zap.Error(err))
		return nil, err
	}
	return items, nil
}
