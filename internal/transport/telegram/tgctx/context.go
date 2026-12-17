package tgctx

import (
	"context"
	"giftBot/internal/domain/profile"

	"github.com/go-telegram/bot/models"
)

type profileKey struct{}

// WithProfile сохраняет профиль пользователя в контекст запроса.
func WithProfile(ctx context.Context, p *profile.Model) context.Context {
	return context.WithValue(ctx, profileKey{}, p)
}

// Profile извлекает профиль пользователя из контекста.
func Profile(ctx context.Context) (*profile.Model, bool) {
	p, ok := ctx.Value(profileKey{}).(*profile.Model)
	return p, ok && p != nil
}

// ExtractUser безопасно извлекает отправителя и chatID (если доступен) из любого типа Update.
func ExtractUser(update *models.Update) (user *models.User, chatID int64, ok bool) {
	if update == nil {
		return nil, 0, false
	}

	switch {
	case update.Message != nil && update.Message.From != nil:
		return update.Message.From, update.Message.Chat.ID, true
	case update.CallbackQuery != nil:
		cid := update.CallbackQuery.From.ID
		if update.CallbackQuery.Message.Message != nil {
			cid = update.CallbackQuery.Message.Message.Chat.ID
		} else if update.CallbackQuery.Message.InaccessibleMessage != nil {
			cid = update.CallbackQuery.Message.InaccessibleMessage.Chat.ID
		}
		return &update.CallbackQuery.From, cid, true
	case update.EditedMessage != nil && update.EditedMessage.From != nil:
		return update.EditedMessage.From, update.EditedMessage.Chat.ID, true
	case update.InlineQuery != nil && update.InlineQuery.From != nil:
		return update.InlineQuery.From, 0, true
	default:
		return nil, 0, false
	}
}
