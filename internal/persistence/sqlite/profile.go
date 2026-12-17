package sqlite

import (
	"context"
	"errors"
	"giftBot/internal/domain/profile"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

type ProfileRepository struct {
	*BaseRepository[profile.Model]
}

func NewProfileRepository(db *gorm.DB, logger *zap.Logger) profile.Repository {
	return &ProfileRepository{
		BaseRepository: NewBaseRepository[profile.Model](db, logger),
	}
}

func (r *ProfileRepository) GetByTelegramID(ctx context.Context, telegramID int64) (*profile.Model, error) {
	var obj profile.Model

	err := r.db.WithContext(ctx).Where("telegram_id = ?", telegramID).First(&obj).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		r.logger.Error("failed to get profile by telegram id", zap.Int64("telegram_id", telegramID), zap.Error(err))
		return nil, err
	}

	return &obj, nil
}
