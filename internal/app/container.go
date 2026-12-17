package app

import (
	"giftBot/internal/config"
	"giftBot/internal/domain/profile"
	"giftBot/internal/domain/saving"
	"giftBot/internal/domain/wish"
	sql "giftBot/internal/persistence/sqlite"
	"giftBot/internal/transport/telegram"

	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Container struct {
	db          *gorm.DB
	ProfileSrv  *profile.Service
	WishSrv     *wish.Service
	SavingSrv   *saving.Service
	TelegramBot *telegram.Bot
}

func NewContainer(cfg config.Config, logger *zap.Logger) (*Container, error) {
	db, err := gorm.Open(sqlite.Open(cfg.Database.Path), &gorm.Config{})
	if err != nil {
		return nil, err
	}

	if err := db.AutoMigrate(
		&profile.Model{},
		&wish.Model{},
		&saving.Model{},
		&saving.Entry{},
	); err != nil {
		return nil, err
	}

	// Repositories
	profileRepo := sql.NewProfileRepository(db, logger)
	wishRepo := sql.NewWishRepository(db, logger)
	savingRepo := sql.NewSavingRepository(db, logger)

	// Domain services
	profileSrv := profile.NewService(profileRepo, cfg.Telegram.AllowedIDs, logger)
	wishSrv := wish.NewService(wishRepo, logger)
	savingSrv := saving.NewService(savingRepo, wishSrv, logger)

	// Transports
	tgBot, err := telegram.New(cfg.Telegram, profileSrv, wishSrv, savingSrv, logger)
	if err != nil {
		return nil, err
	}

	return &Container{
		db:          db,
		ProfileSrv:  profileSrv,
		WishSrv:     wishSrv,
		SavingSrv:   savingSrv,
		TelegramBot: tgBot,
	}, nil
}

func (c *Container) Close() error {
	if c == nil || c.db == nil {
		return nil
	}
	sqlDB, err := c.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}
