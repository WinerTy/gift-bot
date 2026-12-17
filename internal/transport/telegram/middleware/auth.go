package middleware

import (
	"context"
	"giftBot/internal/domain/profile"
	"giftBot/internal/transport/telegram/message"
	"giftBot/internal/transport/telegram/tgctx"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

// ProfileProvider описывает методы сервиса профиля, необходимые middleware авторизации.
type ProfileProvider interface {
	IsAllowed(telegramID int64) bool
	GetByTelegramID(ctx context.Context, telegramID int64) (*profile.Model, error)
}

// AuthAndLoadProfile проверяет, входит ли пользователь в список разрешённых ID,
// и подгружает его профиль в context.Context (если он уже зарегистрирован).
func AuthAndLoadProfile(profiles ProfileProvider, logger *zap.Logger) bot.Middleware {
	return func(next bot.HandlerFunc) bot.HandlerFunc {
		return func(ctx context.Context, b *bot.Bot, update *models.Update) {
			user, chatID, ok := tgctx.ExtractUser(update)
			if !ok {
				return
			}

			if !profiles.IsAllowed(user.ID) {
				logger.Warn("unauthorized telegram access attempt",
					zap.Int64("user_id", user.ID),
					zap.String("username", user.Username),
				)
				denyAccess(ctx, b, update, chatID)
				return
			}

			prof, err := profiles.GetByTelegramID(ctx, user.ID)
			if err != nil {
				logger.Error("failed to load user profile",
					zap.Int64("user_id", user.ID),
					zap.Error(err),
				)
				notifyError(ctx, b, update, chatID, "Произошла внутренняя ошибка. Попробуйте позже.")
				return
			}

			if prof != nil {
				ctx = tgctx.WithProfile(ctx, prof)
			}

			next(ctx, b, update)
		}
	}
}

// RequireProfile гарантирует, что у пользователя уже создан профиль в БД.
// Подключается к хендлерам, которым обязателен зарегистрированный профиль.
func RequireProfile() bot.Middleware {
	return func(next bot.HandlerFunc) bot.HandlerFunc {
		return func(ctx context.Context, b *bot.Bot, update *models.Update) {
			if _, ok := tgctx.Profile(ctx); !ok {
				_, chatID, hasUser := tgctx.ExtractUser(update)
				if !hasUser {
					return
				}
				if update.CallbackQuery != nil {
					_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
						CallbackQueryID: update.CallbackQuery.ID,
						Text:            "Сначала завершите регистрацию через /start",
						ShowAlert:       true,
					})
					return
				}
				if chatID != 0 {
					_, _ = message.Show(ctx, b, &bot.SendMessageParams{
						ChatID: chatID,
						Text:   "Пожалуйста, сначала создайте профиль командой /start.",
					})
				}
				return
			}
			next(ctx, b, update)
		}
	}
}

func denyAccess(ctx context.Context, b *bot.Bot, update *models.Update, chatID int64) {
	if update.CallbackQuery != nil {
		_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
			CallbackQueryID: update.CallbackQuery.ID,
			Text:            "У вас нет доступа к этому боту.",
			ShowAlert:       true,
		})
		return
	}
	if chatID != 0 {
		_, _ = message.Show(ctx, b, &bot.SendMessageParams{
			ChatID: chatID,
			Text:   "У вас нет доступа к этому боту.",
		})
	}
}

func notifyError(ctx context.Context, b *bot.Bot, update *models.Update, chatID int64, msg string) {
	if update.CallbackQuery != nil {
		_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
			CallbackQueryID: update.CallbackQuery.ID,
			Text:            msg,
			ShowAlert:       true,
		})
		return
	}
	if chatID != 0 {
		_, _ = message.Show(ctx, b, &bot.SendMessageParams{
			ChatID: chatID,
			Text:   msg,
		})
	}
}
