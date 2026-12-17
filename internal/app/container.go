package app

import (
	"context"
	"giftBot/internal/config"
	"giftBot/internal/domain/profile"
	"giftBot/internal/domain/saving"
	"giftBot/internal/domain/wish"
	sql "giftBot/internal/persistence/sqlite"
	"giftBot/internal/transport/miniapp"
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
	MiniApp     *miniapp.Server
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
	miniURL := ""
	if cfg.MiniApp.Enabled {
		miniURL = cfg.MiniApp.URL
	}
	tgBot, err := telegram.New(cfg.Telegram, profileSrv, wishSrv, savingSrv, logger, miniURL)
	if err != nil {
		return nil, err
	}

	var web *miniapp.Server
	if cfg.MiniApp.Enabled {
		web = miniapp.New(cfg, profileSrv, wishSrv, savingSrv, tgBot.Client(), logger)
	}
	return &Container{
		db:          db,
		ProfileSrv:  profileSrv,
		WishSrv:     wishSrv,
		SavingSrv:   savingSrv,
		TelegramBot: tgBot,
		MiniApp:     web,
	}, nil
}

func (c *Container) Run(ctx context.Context) error {
	if c.MiniApp == nil {
		c.TelegramBot.Start(ctx)
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan error, 2)
	go func() { c.TelegramBot.Start(ctx); results <- nil }()
	go func() { results <- c.MiniApp.Run(ctx) }()
	first := <-results
	cancel()
	second := <-results
	if first != nil {
		return first
	}
	return second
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
