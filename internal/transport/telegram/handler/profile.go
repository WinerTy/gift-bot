package handler

import (
	"context"
	"errors"
	"fmt"
	"giftBot/internal/domain/profile"
	"giftBot/internal/transport/telegram/keyboard"
	"giftBot/internal/transport/telegram/tgctx"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

const PrefixProfileGender = "profile:gender:"

// ProfileService описывает бизнес-операции профиля, используемые хендлером.
type ProfileService interface {
	CreateProfile(ctx context.Context, params profile.CreateProfileParams) (*profile.Model, error)
}

type ProfileHandler struct {
	srv    ProfileService
	logger *zap.Logger
}

func NewProfileHandler(srv ProfileService, logger *zap.Logger) *ProfileHandler {
	return &ProfileHandler{
		srv:    srv,
		logger: logger,
	}
}

// Start обрабатывает команду /start.
func (h *ProfileHandler) Start(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update.Message == nil || update.Message.From == nil {
		return
	}

	if prof, ok := tgctx.Profile(ctx); ok {
		_, err := b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID:      update.Message.Chat.ID,
			Text:        fmt.Sprintf("С возвращением, %s!\n\nСохраняйте идеи подарков для себя и партнёра. Начните с «➕ Добавить желание» или откройте список ниже.", prof.Name),
			ReplyMarkup: keyboard.MainMenu(),
		})
		if err != nil {
			h.logger.Error("failed to send welcome back message", zap.Error(err))
		}
		return
	}

	_, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID:      update.Message.Chat.ID,
		Text:        "Привет! Давай создадим твой профиль.\nВыбери свой пол:",
		ReplyMarkup: keyboard.SelectGender(PrefixProfileGender),
	})
	if err != nil {
		h.logger.Error("failed to send registration prompt", zap.Error(err))
	}
}

// OnSelectGender завершает регистрацию пользователя после нажатия на inline-кнопку выбора пола.
func (h *ProfileHandler) OnSelectGender(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}

	defer func() {
		_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
		})
	}()

	_, chatID, _ := tgctx.ExtractUser(update)

	if prof, ok := tgctx.Profile(ctx); ok {
		h.removeInlineKeyboard(ctx, b, cb, fmt.Sprintf("Профиль уже создан (%s).", prof.Name))
		return
	}

	gender := strings.TrimPrefix(cb.Data, PrefixProfileGender)
	name := buildDisplayName(&cb.From)

	prof, err := h.srv.CreateProfile(ctx, profile.CreateProfileParams{
		Name:       name,
		TelegramID: cb.From.ID,
		Gender:     gender,
	})
	if err != nil {
		if errors.Is(err, profile.ErrProfileAlreadyExists) {
			h.removeInlineKeyboard(ctx, b, cb, "Профиль уже существует.")
			return
		}
		h.logger.Error("failed to create profile", zap.Int64("user_id", cb.From.ID), zap.Error(err))
		if chatID != 0 {
			_, _ = b.SendMessage(ctx, &bot.SendMessageParams{
				ChatID: chatID,
				Text:   "Не удалось создать профиль. Попробуйте ещё раз через /start.",
			})
		}
		return
	}

	h.removeInlineKeyboard(ctx, b, cb, fmt.Sprintf("Готово! Профиль для %s создан.", prof.Name))

	if chatID != 0 {
		_, err = b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID:      chatID,
			Text:        "Профиль готов!\n\n«➕ Добавить желание» — сохранить идею подарка с фото.\n«💝 Желания партнёра» — выбрать подарок.\n«🤝 Общие желания» — ваши совместные планы.\n«🐷 Копилки» — откладывать деньги на подарки.",
			ReplyMarkup: keyboard.MainMenu(),
		})
		if err != nil {
			h.logger.Error("failed to send main menu after registration", zap.Error(err))
		}
	}
}

// ShowProfile отображает информацию о текущем профиле пользователя.
func (h *ProfileHandler) ShowProfile(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update.Message == nil {
		return
	}
	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return
	}

	text := fmt.Sprintf(
		"👤 Профиль\n\nИмя: %s\nПол: %s\nTelegram ID: %d",
		prof.Name,
		formatGender(prof.Gender),
		prof.TelegramID,
	)

	_, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID:      update.Message.Chat.ID,
		Text:        text,
		ReplyMarkup: keyboard.MainMenu(),
	})
	if err != nil {
		h.logger.Error("failed to send profile info", zap.Error(err))
	}
}

func (h *ProfileHandler) removeInlineKeyboard(ctx context.Context, b *bot.Bot, cb *models.CallbackQuery, newText string) {
	if cb.Message.Message == nil {
		return
	}
	_, err := b.EditMessageText(ctx, &bot.EditMessageTextParams{
		ChatID:    cb.Message.Message.Chat.ID,
		MessageID: cb.Message.Message.ID,
		Text:      newText,
	})
	if err != nil {
		h.logger.Debug("failed to edit registration message", zap.Error(err))
	}
}

func buildDisplayName(u *models.User) string {
	fullName := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if fullName != "" {
		return fullName
	}
	if u.Username != "" {
		return u.Username
	}
	return "Пользователь"
}

func formatGender(g profile.Gender) string {
	switch g {
	case profile.GenderMale:
		return "Мужской"
	case profile.GenderFemale:
		return "Женский"
	default:
		return "Не указан"
	}
}
