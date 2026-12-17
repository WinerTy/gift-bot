package handler

import (
	"context"
	"errors"
	"fmt"
	"giftBot/internal/domain/wish"
	"giftBot/internal/transport/telegram/keyboard"
	"giftBot/internal/transport/telegram/state"
	"giftBot/internal/transport/telegram/tgctx"
	"slices"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

func (h *WishHandler) OnSkipPhoto(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}
	draft, chatID, ok := h.requireDraftAtStep(ctx, b, update, StepWishPhoto)
	if !ok {
		return
	}
	h.answerCallback(ctx, b, cb.ID)
	h.removeStepButtons(ctx, b, cb, fmt.Sprintf("Фото добавлено: %d", len(draft.PhotoFileIDs)))
	h.states.Set(cb.From.ID, StepWishType, draft)
	h.promptType(ctx, b, chatID)
}

func (h *WishHandler) OnFinishDetails(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}
	draft, chatID, ok := h.requireDraftAtStep(ctx, b, update,
		StepWishDescription, StepWishPrice, StepWishLinks, StepWishPhoto)
	if !ok {
		return
	}
	h.answerCallback(ctx, b, cb.ID)
	h.removeStepButtons(ctx, b, cb, "Остальные детали можно добавить позже")
	h.states.Set(cb.From.ID, StepWishType, draft)
	h.promptType(ctx, b, chatID)
}

func (h *WishHandler) onPhotoInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	draft, ok := entry.Data.(*wishDraft)
	if !ok || draft == nil {
		h.states.Clear(update.Message.From.ID)
		return
	}
	fileID := photoFileID(update.Message)
	if fileID == "" {
		h.promptPhoto(ctx, b, update.Message.Chat.ID, len(draft.PhotoFileIDs))
		return
	}
	if slices.Contains(draft.PhotoFileIDs, fileID) {
		return
	}
	if len(draft.PhotoFileIDs) >= wish.MaxPhotos {
		h.sendOrEdit(ctx, b, update.Message.Chat.ID, 0,
			fmt.Sprintf("Можно добавить не больше %d фото. Уже добавленные фото сохранены в черновике. Нажмите «Готово».", wish.MaxPhotos),
			keyboard.WishPhotoInput(len(draft.PhotoFileIDs)))
		return
	}
	draft.PhotoFileIDs = append(draft.PhotoFileIDs, fileID)
	h.states.Set(update.Message.From.ID, StepWishPhoto, draft)
	h.promptPhoto(ctx, b, update.Message.Chat.ID, len(draft.PhotoFileIDs))
}

func (h *WishHandler) onEditPhotoInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	ec, prof, ok := h.extractEditSession(ctx, update, entry)
	if !ok {
		return
	}
	markup := keyboard.WishPhotoEdit(ec.Origin, ec.WishID, ec.Page)
	fileID := photoFileID(update.Message)
	if fileID == "" {
		h.sendOrEdit(ctx, b, update.Message.Chat.ID, 0,
			"Отправьте фото по одному или альбомом через скрепку → «Фото», не как файл. После загрузки нажмите «Готово».", markup)
		return
	}
	updated, err := h.srv.AddPhoto(ctx, ec.WishID, prof.ID, fileID)
	if err != nil {
		text := "Не удалось добавить фото. Уже сохранённые фото не изменились. Отправьте его ещё раз или нажмите «Готово»."
		if errors.Is(err, wish.ErrTooManyPhotos) {
			text = fmt.Sprintf("Можно добавить не больше %d фото. Уже сохранённые фото не изменились. Нажмите «Готово».", wish.MaxPhotos)
		} else {
			h.logger.Error("failed to add wish photo", zap.Uint("wish_id", ec.WishID), zap.Error(err))
		}
		h.sendOrEdit(ctx, b, update.Message.Chat.ID, 0, text, markup)
		return
	}
	h.sendOrEdit(ctx, b, update.Message.Chat.ID, 0,
		fmt.Sprintf("✅ Фото сохранены: %d из %d.\n\nМожно отправить ещё фото или нажать «Готово».", len(updated.Photos()), wish.MaxPhotos), markup)
}

func (h *WishHandler) OnViewPhoto(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}
	prof, ok := tgctx.Profile(ctx)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}
	_, wishID, _, ok := parseOriginWishPage(cb.Data, keyboard.PrefixWishPhoto)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}
	item, err := h.srv.GetForViewer(ctx, wishID, prof.ID)
	if err != nil {
		h.handleWishCallbackError(ctx, b, cb.ID, err)
		return
	}
	photos := item.Photos()
	if len(photos) == 0 {
		_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            "У этого подарка нет фото",
		})
		return
	}
	chatID, _ := extractCallbackMessageTarget(cb)
	if len(photos) == 1 {
		_, err = b.SendPhoto(ctx, &bot.SendPhotoParams{
			ChatID:  chatID,
			Photo:   &models.InputFileString{Data: photos[0]},
			Caption: item.Title,
		})
	} else {
		media := make([]models.InputMedia, 0, len(photos))
		for i, fileID := range photos {
			photo := &models.InputMediaPhoto{Media: fileID}
			if i == 0 {
				photo.Caption = item.Title
			}
			media = append(media, photo)
		}
		_, err = b.SendMediaGroup(ctx, &bot.SendMediaGroupParams{ChatID: chatID, Media: media})
	}
	if err != nil {
		h.logger.Error("failed to send wish photos", zap.Uint("wish_id", wishID), zap.Error(err))
		_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            "Не удалось открыть фото. Попробуйте ещё раз.",
			ShowAlert:       true,
		})
		return
	}
	h.answerCallback(ctx, b, cb.ID)
}

func (h *WishHandler) promptPhoto(ctx context.Context, b *bot.Bot, chatID int64, count int) {
	_, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID:      chatID,
		Text:        fmt.Sprintf("Фото · 5 из 6\n\nДобавлено: %d из %d. Отправьте фото подарка по одному или альбомом через скрепку → «Фото», не как файл. После загрузки нажмите «Готово».\n\nФото необязательны — их можно добавить позже.", count, wish.MaxPhotos),
		ReplyMarkup: keyboard.WishPhotoInput(count),
	})
	if err != nil {
		h.logger.Error("failed to send wish photo prompt", zap.Error(err))
	}
}

func photoFileID(message *models.Message) string {
	var best models.PhotoSize
	for _, photo := range message.Photo {
		if photo.FileID != "" && (best.FileID == "" || photo.Width*photo.Height > best.Width*best.Height) {
			best = photo
		}
	}
	return best.FileID
}
