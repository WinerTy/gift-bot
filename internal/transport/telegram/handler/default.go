package handler

import (
	"context"
	"giftBot/internal/transport/telegram/keyboard"
	"giftBot/internal/transport/telegram/message"
	"giftBot/internal/transport/telegram/state"
	"giftBot/internal/transport/telegram/tgctx"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

// StepHandler обрабатывает сообщение пользователя на конкретном шаге FSM.
type StepHandler func(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry)

type DefaultHandler struct {
	states       *state.Store
	stepHandlers map[state.Step]StepHandler
	logger       *zap.Logger
}

func NewDefaultHandler(states *state.Store, logger *zap.Logger) *DefaultHandler {
	return &DefaultHandler{
		states:       states,
		stepHandlers: make(map[state.Step]StepHandler),
		logger:       logger,
	}
}

// RegisterStep регистрирует обработчик конкретного шага многошагового диалога.
func (h *DefaultHandler) RegisterStep(step state.Step, fn StepHandler) {
	h.stepHandlers[step] = fn
}

// Handle обрабатывает все апдейты, не попавшие под точные маршруты команд и кнопок.
func (h *DefaultHandler) Handle(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update.CallbackQuery != nil {
		_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
			CallbackQueryID: update.CallbackQuery.ID,
			Text:            "Действие устарело или неизвестно",
		})
		return
	}

	if update.Message == nil || update.Message.From == nil {
		return
	}

	if _, ok := tgctx.Profile(ctx); !ok {
		_, _ = message.Show(ctx, b, &bot.SendMessageParams{
			ChatID: update.Message.Chat.ID,
			Text:   "Пожалуйста, начните работу с ботом командой /start.",
		})
		return
	}

	// Если пользователь находится в активном многошаговом диалоге — передаём управление шагу
	if entry, ok := h.states.Get(update.Message.From.ID); ok {
		if stepFn, exists := h.stepHandlers[entry.Step]; exists {
			if update.Message.Text == "" && entry.Step != StepWishPhoto && entry.Step != StepWishEditPhoto {
				_, _ = message.Show(ctx, b, &bot.SendMessageParams{
					ChatID: update.Message.Chat.ID,
					Text:   "На этом шаге нужен текст. Отправьте сообщение или нажмите /cancel для отмены.",
				})
				return
			}
			stepFn(ctx, b, update, entry)
			return
		}
	}

	_, err := message.Show(ctx, b, &bot.SendMessageParams{
		ChatID:      update.Message.Chat.ID,
		Text:        "Неизвестная команда. Воспользуйтесь кнопками меню или /start.",
		ReplyMarkup: keyboard.MainMenu(),
	})
	if err != nil {
		h.logger.Error("failed to send default fallback message", zap.Error(err))
	}
}
