package sqlite

import (
	"context"
	"errors"
	"giftBot/internal/domain/money"
	"giftBot/internal/domain/saving"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

type SavingRepository struct {
	*BaseRepository[saving.Model]
}

func NewSavingRepository(db *gorm.DB, logger *zap.Logger) saving.Repository {
	return &SavingRepository{
		BaseRepository: NewBaseRepository[saving.Model](db, logger),
	}
}

func (r *SavingRepository) GetCurrentPersonal(ctx context.Context, wishID uint, ownerID uint) (*saving.Model, error) {
	var obj saving.Model
	err := r.db.WithContext(ctx).
		Where("wish_id = ? AND is_shared = ? AND owner_id = ? AND status != ?", wishID, false, ownerID, saving.StatusCancelled).
		Order("id DESC").
		First(&obj).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		r.logger.Error("failed to get personal saving", zap.Uint("wish_id", wishID), zap.Error(err))
		return nil, err
	}
	return &obj, nil
}

func (r *SavingRepository) GetCurrentShared(ctx context.Context, wishID uint) (*saving.Model, error) {
	var obj saving.Model
	err := r.db.WithContext(ctx).
		Where("wish_id = ? AND is_shared = ? AND status != ?", wishID, true, saving.StatusCancelled).
		Order("id DESC").
		First(&obj).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		r.logger.Error("failed to get shared saving", zap.Uint("wish_id", wishID), zap.Error(err))
		return nil, err
	}
	return &obj, nil
}

func (r *SavingRepository) ListActiveForProfile(ctx context.Context, profileID uint) ([]saving.Model, error) {
	var items []saving.Model
	err := r.db.WithContext(ctx).
		Where("status = ? AND (is_shared = ? OR owner_id = ?)", saving.StatusActive, true, profileID).
		Order("updated_at DESC").
		Find(&items).Error
	if err != nil {
		r.logger.Error("failed to list active savings", zap.Uint("profile_id", profileID), zap.Error(err))
		return nil, err
	}
	return items, nil
}

func (r *SavingRepository) ApplyDelta(ctx context.Context, savingID uint, actorProfileID uint, delta money.Money) (*saving.Model, error) {
	var updated saving.Model

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current saving.Model
		if err := tx.First(&current, savingID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return saving.ErrSavingNotFound
			}
			return err
		}
		if current.Status != saving.StatusActive {
			return saving.ErrSavingNotActive
		}

		actualDelta := delta
		newSaved := current.SavedAmount + delta
		if newSaved < 0 {
			actualDelta = -current.SavedAmount
			newSaved = 0
		}

		current.SavedAmount = newSaved
		if err := tx.Save(&current).Error; err != nil {
			return err
		}

		if actualDelta != 0 {
			entry := saving.Entry{
				SavingID:  current.ID,
				ProfileID: actorProfileID,
				Amount:    actualDelta,
			}
			if err := tx.Create(&entry).Error; err != nil {
				return err
			}
		}

		updated = current
		return nil
	})
	if err != nil {
		r.logger.Error("failed to apply saving delta", zap.Uint("saving_id", savingID), zap.Error(err))
		return nil, err
	}

	return &updated, nil
}

func (r *SavingRepository) ListContributions(ctx context.Context, savingID uint) ([]saving.Contribution, error) {
	type row struct {
		ProfileID uint
		Total     int64
	}
	var rows []row
	err := r.db.WithContext(ctx).
		Model(&saving.Entry{}).
		Select("profile_id, COALESCE(SUM(amount), 0) AS total").
		Where("saving_id = ?", savingID).
		Group("profile_id").
		Order("total DESC").
		Scan(&rows).Error
	if err != nil {
		r.logger.Error("failed to list saving contributions", zap.Uint("saving_id", savingID), zap.Error(err))
		return nil, err
	}

	res := make([]saving.Contribution, 0, len(rows))
	for _, r := range rows {
		if r.Total <= 0 {
			continue
		}
		res = append(res, saving.Contribution{
			ProfileID: r.ProfileID,
			Amount:    money.Money(r.Total),
		})
	}
	return res, nil
}
