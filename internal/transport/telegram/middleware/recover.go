package middleware

import (
	"context"
	"giftBot/internal/transport/telegram/tgctx"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

// RecoverAndLog перехватывает паники в хендлерах и логирует входящие апдейты.
func RecoverAndLog(logger *zap.Logger) bot.Middleware {
	return func(next bot.HandlerFunc) bot.HandlerFunc {
		return func(ctx context.Context, b *bot.Bot, update *models.Update) {
			start := time.Now()
			var userID int64
			if u, _, ok := tgctx.ExtractUser(update); ok {
				userID = u.ID
			}

			defer func() {
				if rec := recover(); rec != nil {
					logger.Error("panic recovered in telegram handler",
						zap.Any("panic", rec),
						zap.Int64("update_id", update.ID),
						zap.Int64("user_id", userID),
						zap.Stack("stack"),
					)
				}
			}()

			next(ctx, b, update)

			logger.Debug("telegram update processed",
				zap.Int64("update_id", update.ID),
				zap.Int64("user_id", userID),
				zap.Duration("duration", time.Since(start)),
			)
		}
	}
}
