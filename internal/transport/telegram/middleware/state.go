package middleware

import (
	"context"
	"giftBot/internal/transport/telegram/state"
	"giftBot/internal/transport/telegram/tgctx"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// ClearState сбрасывает незавершённый шаг диалога пользователя при переходе в другой раздел меню.
func ClearState(states *state.Store) bot.Middleware {
	return func(next bot.HandlerFunc) bot.HandlerFunc {
		return func(ctx context.Context, b *bot.Bot, update *models.Update) {
			if user, _, ok := tgctx.ExtractUser(update); ok {
				states.Clear(user.ID)
			}
			next(ctx, b, update)
		}
	}
}
