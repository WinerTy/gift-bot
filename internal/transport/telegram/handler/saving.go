package handler

import (
	"context"
	"errors"
	"fmt"
	"giftBot/internal/domain/money"
	"giftBot/internal/domain/saving"
	"giftBot/internal/domain/wish"
	"giftBot/internal/transport/telegram/keyboard"
	"giftBot/internal/transport/telegram/message"
	"giftBot/internal/transport/telegram/state"
	"giftBot/internal/transport/telegram/tgctx"
	"strconv"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

const (
	StepSavingStartTarget  state.Step = "sav:start_target"
	StepSavingDeposit      state.Step = "sav:deposit"
	StepSavingWithdraw     state.Step = "sav:withdraw"
	StepSavingUpdateTarget state.Step = "sav:update_target"
)

type savingService interface {
	StartSaving(ctx context.Context, params saving.StartSavingParams) (*saving.Model, error)
	GetForWish(ctx context.Context, w *wish.Model, viewerID uint) (*saving.Model, []saving.Contribution, error)
	GetByID(ctx context.Context, savingID uint, viewerID uint) (*saving.Model, []saving.Contribution, error)
	ListActiveForUser(ctx context.Context, viewerID uint) ([]saving.Model, error)
	Deposit(ctx context.Context, savingID uint, actorID uint, amount money.Money) (*saving.Model, error)
	Withdraw(ctx context.Context, savingID uint, actorID uint, amount money.Money) (*saving.Model, error)
	UpdateTarget(ctx context.Context, savingID uint, actorID uint, newTarget money.Money) (*saving.Model, error)
	Complete(ctx context.Context, savingID uint, actorID uint) (*saving.Model, error)
	Cancel(ctx context.Context, savingID uint, actorID uint) error
}

type savingWishLookup interface {
	GetForViewer(ctx context.Context, wishID uint, viewerProfileID uint) (*wish.Model, error)
	GetByIDs(ctx context.Context, ids []uint) (map[uint]wish.Model, error)
}

type SavingHandler struct {
	srv      savingService
	wishes   savingWishLookup
	profiles AuthorLookup
	states   *state.Store
	logger   *zap.Logger
}

func NewSavingHandler(
	srv savingService,
	wishes savingWishLookup,
	profiles AuthorLookup,
	states *state.Store,
	logger *zap.Logger,
) *SavingHandler {
	return &SavingHandler{
		srv:      srv,
		wishes:   wishes,
		profiles: profiles,
		states:   states,
		logger:   logger,
	}
}

func (h *SavingHandler) RegisterSteps(def *DefaultHandler) {
	def.RegisterStep(StepSavingStartTarget, h.onStartTargetInput)
	def.RegisterStep(StepSavingDeposit, h.onDepositInput)
	def.RegisterStep(StepSavingWithdraw, h.onWithdrawInput)
	def.RegisterStep(StepSavingUpdateTarget, h.onUpdateTargetInput)
}

// ShowSavings отображает список активных копилок пользователя (личных и общих).
func (h *SavingHandler) ShowSavings(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update.Message == nil {
		return
	}
	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return
	}
	h.renderSavingsList(ctx, b, update.Message.Chat.ID, 0, prof.ID, 0)
}

// OnSavingsPage переключает страницу списка копилок (sav:list:<page>).
func (h *SavingHandler) OnSavingsPage(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}
	defer h.answerCallback(ctx, b, cb.ID)

	h.states.Clear(cb.From.ID)

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return
	}

	page, _ := strconv.Atoi(strings.TrimPrefix(cb.Data, keyboard.PrefixSavingList))
	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	h.renderSavingsList(ctx, b, chatID, msgID, prof.ID, page)
}

// OnStartSaving создаёт копилку для подарка (или запрашивает целевую сумму, если цена у подарка не задана).
func (h *SavingHandler) OnStartSaving(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	id64, err := strconv.ParseUint(strings.TrimPrefix(cb.Data, keyboard.PrefixSavingStart), 10, 64)
	if err != nil || id64 == 0 {
		h.answerCallback(ctx, b, cb.ID)
		return
	}
	wishID := uint(id64)

	w, err := h.wishes.GetForViewer(ctx, wishID, prof.ID)
	if err != nil {
		h.handleSavingError(ctx, b, cb.ID, err)
		return
	}

	// Если копилка уже есть — просто открываем её
	existing, contribs, err := h.srv.GetForWish(ctx, w, prof.ID)
	if err == nil && existing != nil && existing.Status == saving.StatusActive {
		h.answerCallback(ctx, b, cb.ID)
		chatID, msgID := extractCallbackMessageTarget(cb)
		h.renderSavingCard(ctx, b, chatID, msgID, existing, contribs, prof.ID, "")
		return
	}

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	// Если у подарка не задана положительная цена — просим ввести целевую сумму в рублях
	if w.Price == nil || *w.Price <= 0 {
		h.answerCallback(ctx, b, cb.ID)
		h.states.Set(cb.From.ID, StepSavingStartTarget, wishID)
		origin := h.resolveOriginForWish(w, prof.ID)
		backCb := fmt.Sprintf("%s%s:%d:0", keyboard.PrefixWishView, origin, w.ID)
		h.sendOrEdit(ctx, b, chatID, msgID,
			fmt.Sprintf("🐷 Копилка на «%s»\n\nУ подарка не указана цена. Введите целевую сумму накопления в целых рублях (например: 5000):", w.Title),
			keyboard.SavingInputCancel(backCb),
		)
		return
	}

	sav, err := h.srv.StartSaving(ctx, saving.StartSavingParams{
		WishID:       wishID,
		ActorID:      prof.ID,
		TargetAmount: *w.Price,
	})
	if err != nil {
		h.handleSavingError(ctx, b, cb.ID, err)
		return
	}

	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            "🐷 Копилка открыта!",
	})
	h.renderSavingCard(ctx, b, chatID, msgID, sav, nil, prof.ID, "")
}

// OnViewSaving отображает карточку копилки (sav:view:<savingID>).
func (h *SavingHandler) OnViewSaving(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}

	h.states.Clear(cb.From.ID)

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	savingID, ok := parseUintAfterPrefix(cb.Data, keyboard.PrefixSavingView)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	sav, contribs, err := h.srv.GetByID(ctx, savingID, prof.ID)
	if err != nil {
		h.handleSavingError(ctx, b, cb.ID, err)
		return
	}
	h.answerCallback(ctx, b, cb.ID)

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	h.renderSavingCard(ctx, b, chatID, msgID, sav, contribs, prof.ID, "")
}

// OnQuickAdd обрабатывает кнопки быстрого пополнения (+500 / +1000 / +5000 ₽).
func (h *SavingHandler) OnQuickAdd(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	rest := strings.TrimPrefix(cb.Data, keyboard.PrefixSavingQuickAdd)
	parts := strings.Split(rest, ":")
	if len(parts) != 2 {
		h.answerCallback(ctx, b, cb.ID)
		return
	}
	id64, err1 := strconv.ParseUint(parts[0], 10, 64)
	rub, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || id64 == 0 || rub <= 0 {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	updated, err := h.srv.Deposit(ctx, uint(id64), prof.ID, money.FromRubles(rub))
	if err != nil {
		h.handleSavingError(ctx, b, cb.ID, err)
		return
	}

	_, contribs, _ := h.srv.GetByID(ctx, updated.ID, prof.ID)

	toast := fmt.Sprintf("+%d ₽ в копилку!", rub)
	if updated.IsGoalReached() {
		toast = "🎉 Целевая сумма собрана!"
	}
	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            toast,
	})

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	h.renderSavingCard(ctx, b, chatID, msgID, updated, contribs, prof.ID, "")
}

// OnPromptInput запрашивает ввод произвольной суммы пополнения, списания или новой цели (sav:in:<mode>:<savingID>).
func (h *SavingHandler) OnPromptInput(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	rest := strings.TrimPrefix(cb.Data, keyboard.PrefixSavingInput)
	parts := strings.Split(rest, ":")
	if len(parts) != 2 {
		h.answerCallback(ctx, b, cb.ID)
		return
	}
	mode := parts[0]
	id64, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil || id64 == 0 {
		h.answerCallback(ctx, b, cb.ID)
		return
	}
	savingID := uint(id64)

	if _, _, err := h.srv.GetByID(ctx, savingID, prof.ID); err != nil {
		h.handleSavingError(ctx, b, cb.ID, err)
		return
	}
	h.answerCallback(ctx, b, cb.ID)

	var (
		step   state.Step
		prompt string
	)
	switch mode {
	case "dep":
		step = StepSavingDeposit
		prompt = "➕ Введите сумму пополнения копилки в целых рублях (например: 1500):"
	case "sub":
		step = StepSavingWithdraw
		prompt = "➖ Введите сумму для списания из копилки в целых рублях:"
	case "trg":
		step = StepSavingUpdateTarget
		prompt = "🎯 Введите новую целевую сумму копилки в целых рублях:"
	default:
		return
	}

	h.states.Set(cb.From.ID, step, savingID)

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	backCb := fmt.Sprintf("%s%d", keyboard.PrefixSavingView, savingID)
	h.sendOrEdit(ctx, b, chatID, msgID, prompt, keyboard.SavingInputCancel(backCb))
}

// OnComplete помечает копилку завершённой ("Подарок куплен").
func (h *SavingHandler) OnComplete(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	savingID, ok := parseUintAfterPrefix(cb.Data, keyboard.PrefixSavingComplete)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	updated, err := h.srv.Complete(ctx, savingID, prof.ID)
	if err != nil {
		h.handleSavingError(ctx, b, cb.ID, err)
		return
	}
	_, contribs, _ := h.srv.GetByID(ctx, updated.ID, prof.ID)

	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            "🎉 Поздравляем с покупкой подарка!",
	})

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	h.renderSavingCard(ctx, b, chatID, msgID, updated, contribs, prof.ID, "")
}

// OnCancelAsk запрашивает подтверждение закрытия копилки.
func (h *SavingHandler) OnCancelAsk(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}
	defer h.answerCallback(ctx, b, cb.ID)

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return
	}

	savingID, ok := parseUintAfterPrefix(cb.Data, keyboard.PrefixSavingCancelAsk)
	if !ok {
		return
	}
	if _, _, err := h.srv.GetByID(ctx, savingID, prof.ID); err != nil {
		return
	}

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	h.sendOrEdit(ctx, b, chatID, msgID,
		"Закрыть эту копилку? Прогресс накопления по ней будет сброшен.",
		keyboard.SavingCancelConfirm(savingID),
	)
}

// OnCancelConfirm закрывает копилку и возвращает к списку копилок.
func (h *SavingHandler) OnCancelConfirm(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	savingID, ok := parseUintAfterPrefix(cb.Data, keyboard.PrefixSavingCancelOk)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	if err := h.srv.Cancel(ctx, savingID, prof.ID); err != nil {
		h.handleSavingError(ctx, b, cb.ID, err)
		return
	}

	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            "Копилка закрыта",
	})

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	h.renderSavingsList(ctx, b, chatID, msgID, prof.ID, 0)
}

// OnAbortInput отменяет ввод суммы в FSM.
func (h *SavingHandler) OnAbortInput(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}
	h.states.Clear(cb.From.ID)
	h.answerCallback(ctx, b, cb.ID)

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return
	}
	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID != 0 {
		h.renderSavingsList(ctx, b, chatID, msgID, prof.ID, 0)
	}
}

// --- Обработчики текстового ввода (FSM) ---

func (h *SavingHandler) onStartTargetInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return
	}
	wishID, ok := entry.Data.(uint)
	if !ok || wishID == 0 {
		h.states.Clear(update.Message.From.ID)
		return
	}

	amount, ok := parsePositiveRubles(update.Message.Text)
	if !ok {
		_, _ = message.Show(ctx, b, &bot.SendMessageParams{
			ChatID:      update.Message.Chat.ID,
			Text:        "Введите положительное целое число в рублях (например: 5000):",
			ReplyMarkup: keyboard.SavingInputCancel(""),
		})
		return
	}

	h.states.Clear(update.Message.From.ID)

	sav, err := h.srv.StartSaving(ctx, saving.StartSavingParams{
		WishID:       wishID,
		ActorID:      prof.ID,
		TargetAmount: amount,
	})
	if err != nil {
		_, _ = message.Show(ctx, b, &bot.SendMessageParams{
			ChatID: update.Message.Chat.ID,
			Text:   "Не удалось создать копилку.",
		})
		return
	}

	h.renderSavingCard(ctx, b, update.Message.Chat.ID, 0, sav, nil, prof.ID, "✅ Копилка создана!\n\n")
}

func (h *SavingHandler) onDepositInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	h.applySavingInput(ctx, b, update, entry, func(savingID uint, actorID uint, amt money.Money) (*saving.Model, string, error) {
		sav, err := h.srv.Deposit(ctx, savingID, actorID, amt)
		return sav, fmt.Sprintf("✅ Пополнено на %s!\n\n", amt.String()), err
	})
}

func (h *SavingHandler) onWithdrawInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	h.applySavingInput(ctx, b, update, entry, func(savingID uint, actorID uint, amt money.Money) (*saving.Model, string, error) {
		sav, err := h.srv.Withdraw(ctx, savingID, actorID, amt)
		return sav, fmt.Sprintf("✅ Списано %s.\n\n", amt.String()), err
	})
}

func (h *SavingHandler) onUpdateTargetInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	h.applySavingInput(ctx, b, update, entry, func(savingID uint, actorID uint, amt money.Money) (*saving.Model, string, error) {
		sav, err := h.srv.UpdateTarget(ctx, savingID, actorID, amt)
		return sav, "✅ Целевая сумма обновлена!\n\n", err
	})
}

func (h *SavingHandler) applySavingInput(
	ctx context.Context,
	b *bot.Bot,
	update *models.Update,
	entry state.Entry,
	op func(savingID uint, actorID uint, amt money.Money) (*saving.Model, string, error),
) {
	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return
	}
	savingID, ok := entry.Data.(uint)
	if !ok || savingID == 0 {
		h.states.Clear(update.Message.From.ID)
		return
	}

	amount, ok := parsePositiveRubles(update.Message.Text)
	if !ok {
		backCb := fmt.Sprintf("%s%d", keyboard.PrefixSavingView, savingID)
		_, _ = message.Show(ctx, b, &bot.SendMessageParams{
			ChatID:      update.Message.Chat.ID,
			Text:        "Введите целое положительное число в рублях (например: 1500):",
			ReplyMarkup: keyboard.SavingInputCancel(backCb),
		})
		return
	}

	h.states.Clear(update.Message.From.ID)

	updated, prefix, err := op(savingID, prof.ID, amount)
	if err != nil {
		_, _ = message.Show(ctx, b, &bot.SendMessageParams{
			ChatID: update.Message.Chat.ID,
			Text:   "Операция не выполнена. Возможно, копилка уже закрыта.",
		})
		return
	}

	_, contribs, _ := h.srv.GetByID(ctx, updated.ID, prof.ID)
	h.renderSavingCard(ctx, b, update.Message.Chat.ID, 0, updated, contribs, prof.ID, prefix)
}

// --- Рендеринг ---

func (h *SavingHandler) renderSavingsList(
	ctx context.Context,
	b *bot.Bot,
	chatID int64,
	editMsgID int,
	viewerID uint,
	page int,
) {
	items, err := h.srv.ListActiveForUser(ctx, viewerID)
	if err != nil {
		h.logger.Error("failed to list active savings", zap.Uint("viewer_id", viewerID), zap.Error(err))
		_, _ = message.Show(ctx, b, &bot.SendMessageParams{
			ChatID: chatID,
			Text:   "Не удалось загрузить копилки.",
		})
		return
	}

	wishIDs := make([]uint, 0, len(items))
	for _, s := range items {
		wishIDs = append(wishIDs, s.WishID)
	}
	wishMap, _ := h.wishes.GetByIDs(ctx, wishIDs)

	var text string
	if len(items) == 0 {
		text = "🐷 У вас пока нет активных копилок.\nОткройте подарок в разделе «💝 Желания партнёра» или «🤝 Общие желания» и нажмите «🐷 Начать копить»!"
	} else {
		text = fmt.Sprintf("🐷 Активные копилки (%d):\n🤝 — совместная копилка, 🐷 — личная (скрыта от автора подарка)", len(items))
	}

	markup, _ := keyboard.SavingList(items, wishMap, page)
	h.sendOrEdit(ctx, b, chatID, editMsgID, text, markup)
}

func (h *SavingHandler) renderSavingCard(
	ctx context.Context,
	b *bot.Bot,
	chatID int64,
	editMsgID int,
	sav *saving.Model,
	contribs []saving.Contribution,
	viewerID uint,
	prefixText string,
) {
	w, _ := h.wishes.GetForViewer(ctx, sav.WishID, viewerID)

	var sb strings.Builder
	sb.WriteString(prefixText)

	if sav.IsShared {
		sb.WriteString("🤝 Общая копилка\n")
	} else {
		sb.WriteString("🐷 Личная копилка (скрыта от партнёра)\n")
	}

	if w != nil {
		sb.WriteString("\n🎁 Подарок: ")
		sb.WriteString(w.Title)
		if w.Type == wish.Shared && w.IsPriority {
			sb.WriteString(" 🔥 (актуальный)")
		}
		sb.WriteString("\n")
	}

	pct := sav.ProgressPercent()
	sb.WriteString(fmt.Sprintf("\nПрогресс: %s %d%%", keyboard.ProgressBar(pct, 10), pct))
	sb.WriteString(fmt.Sprintf("\n💰 Накоплено: %s из %s", sav.SavedAmount.String(), sav.TargetAmount.String()))

	if sav.Status == saving.StatusCompleted {
		sb.WriteString("\n✅ Статус: Подарок куплен!")
	} else if sav.IsGoalReached() {
		sb.WriteString("\n🎉 Цель достигнута! Можно покупать подарок.")
	} else {
		sb.WriteString(fmt.Sprintf("\n⏳ Осталось накопить: %s", sav.Remaining().String()))
	}

	if sav.IsShared && len(contribs) > 0 {
		sb.WriteString("\n\n👥 Вклады партнёров:")
		for _, c := range contribs {
			name := fmt.Sprintf("Профиль #%d", c.ProfileID)
			if h.profiles != nil {
				if p, err := h.profiles.GetByID(ctx, c.ProfileID); err == nil && p != nil {
					name = p.Name
				}
			}
			sb.WriteString(fmt.Sprintf("\n• %s: %s", name, c.Amount.String()))
		}
	}

	origin := h.resolveOriginForWish(w, viewerID)
	h.sendOrEdit(ctx, b, chatID, editMsgID, sb.String(), keyboard.SavingCard(sav, origin))
}

func (h *SavingHandler) resolveOriginForWish(w *wish.Model, viewerID uint) string {
	if w == nil {
		return keyboard.OriginPartner
	}
	if w.Type == wish.Shared {
		return keyboard.OriginShared
	}
	if w.CreatedBy == viewerID {
		return keyboard.OriginMy
	}
	return keyboard.OriginPartner
}

func (h *SavingHandler) sendOrEdit(
	ctx context.Context,
	b *bot.Bot,
	chatID int64,
	editMsgID int,
	text string,
	markup models.ReplyMarkup,
) {
	if editMsgID != 0 {
		_, err := message.Edit(ctx, b, &bot.EditMessageTextParams{
			ChatID:      chatID,
			MessageID:   editMsgID,
			Text:        text,
			ReplyMarkup: markup,
		})
		if err != nil {
			h.logger.Error("failed to update saving screen", zap.Error(err))
		}
		return
	}
	_, err := message.Show(ctx, b, &bot.SendMessageParams{
		ChatID:      chatID,
		Text:        text,
		ReplyMarkup: markup,
	})
	if err != nil {
		h.logger.Error("failed to send saving message", zap.Error(err))
	}
}

func (h *SavingHandler) handleSavingError(ctx context.Context, b *bot.Bot, callbackID string, err error) {
	msg := "Не удалось выполнить операцию"
	switch {
	case errors.Is(err, saving.ErrSavingNotFound), errors.Is(err, saving.ErrSavingAccessDenied):
		msg = "Копилка не найдена или недоступна"
	case errors.Is(err, saving.ErrWishReservedByOther):
		msg = "Этот подарок уже забронирован другим пользователем"
	case errors.Is(err, saving.ErrCannotSaveOwnPublicWish):
		msg = "На личное желание копит партнёр. Для совместного сбора измените тип на «Общее»"
	case errors.Is(err, saving.ErrSavingNotActive):
		msg = "Эта копилка уже завершена"
	default:
		h.logger.Error("saving callback error", zap.Error(err))
	}
	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: callbackID,
		Text:            msg,
		ShowAlert:       true,
	})
}

func (h *SavingHandler) answerCallback(ctx context.Context, b *bot.Bot, callbackID string) {
	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: callbackID,
	})
}

func parseUintAfterPrefix(data string, prefix string) (uint, bool) {
	id64, err := strconv.ParseUint(strings.TrimPrefix(data, prefix), 10, 64)
	if err != nil || id64 == 0 {
		return 0, false
	}
	return uint(id64), true
}

func parsePositiveRubles(raw string) (money.Money, bool) {
	cleaned := strings.ReplaceAll(strings.TrimSpace(raw), " ", "")
	rub, err := strconv.ParseInt(cleaned, 10, 64)
	if err != nil || rub <= 0 {
		return 0, false
	}
	return money.FromRubles(rub), true
}
