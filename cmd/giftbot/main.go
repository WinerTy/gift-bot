package main

import (
	"context"
	"giftBot/internal/app"
	"giftBot/internal/config"
	"os"
	"os/signal"
	"syscall"

	"go.uber.org/zap"
)

const cfgPath string = "config/config.yaml"

func main() {
	cfg := config.MustLoad(cfgPath)

	logger, err := zap.NewProduction()
	if err != nil {
		panic(err)
	}
	defer func() {
		_ = logger.Sync()
	}()

	di, err := app.NewContainer(cfg, logger)
	if err != nil {
		logger.Fatal("failed to initialize container", zap.Error(err))
	}
	defer func() {
		if err := di.Close(); err != nil {
			logger.Error("failed to close database", zap.Error(err))
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := di.Run(ctx); err != nil {
		logger.Error("application stopped", zap.Error(err))
	}
}
