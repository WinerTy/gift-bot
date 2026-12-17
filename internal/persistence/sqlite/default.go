package sqlite

import (
	"context"
	"errors"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

type BaseRepository[T any] struct {
	db     *gorm.DB
	logger *zap.Logger
}

func NewBaseRepository[T any](db *gorm.DB, logger *zap.Logger) *BaseRepository[T] {
	return &BaseRepository[T]{
		db:     db,
		logger: logger,
	}
}

func (r *BaseRepository[T]) Create(ctx context.Context, entity *T) error {
	if err := r.db.WithContext(ctx).Create(entity).Error; err != nil {
		r.logger.Error("failed to create entity", zap.Error(err))
		return err
	}
	return nil
}

func (r *BaseRepository[T]) Update(ctx context.Context, entity *T) error {
	if err := r.db.WithContext(ctx).Save(entity).Error; err != nil {
		r.logger.Error("failed to update entity", zap.Error(err))
		return err
	}
	return nil
}

func (r *BaseRepository[T]) GetByID(ctx context.Context, id uint) (*T, error) {
	var entity T
	err := r.db.WithContext(ctx).First(&entity, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		r.logger.Error("failed to get entity by id", zap.Uint("id", id), zap.Error(err))
		return nil, err
	}
	return &entity, nil
}

func (r *BaseRepository[T]) GetByIDs(ctx context.Context, ids []uint) ([]T, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var items []T
	if err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&items).Error; err != nil {
		r.logger.Error("failed to get entities by ids", zap.Error(err))
		return nil, err
	}
	return items, nil
}
