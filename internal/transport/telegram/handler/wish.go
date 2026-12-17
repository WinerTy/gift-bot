package handler

import (
	"context"
	"errors"
	"fmt"
	"giftBot/internal/domain/money"
	"giftBot/internal/domain/profile"
	"giftBot/internal/domain/saving"
	"giftBot/internal/domain/wish"
	"giftBot/internal/transport/telegram/keyboard"
	"giftBot/internal/transport/telegram/state"
	"giftBot/internal/transport/telegram/tgctx"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

const (
	StepWishTitle       state.Step = "wish:title"
	StepWishDescription state.Step = "wish:description"
	StepWishPrice       state.Step = "wish:price"
	StepWishLinks       state.Step = "wish:links"
	StepWishPhoto       state.Step = "wish:photo"
	StepWishType        state.Step = "wish:type"

	StepWishEditTitle state.Step = "wish:edit:title"
	StepWishEditDesc  state.Step = "wish:edit:desc"
	StepWishEditPrice state.Step = "wish:edit:price"
	StepWishEditLinks state.Step = "wish:edit:links"
	StepWishEditPhoto state.Step = "wish:edit:photo"
)

type wishDraft struct {
	Title         string
	Description   string
	Price         *money.Money
	ExternalLinks []string
	PhotoFileIDs  []string
}

type wishEditContext struct {
	WishID uint
	Origin string
	Page   int
}

type WishService interface {
	CreateWish(ctx context.Context, params wish.CreateWishParams) (*wish.Model, error)
	GetForViewer(ctx context.Context, wishID uint, viewerProfileID uint) (*wish.Model, error)
	ListMyWishes(ctx context.Context, profileID uint) ([]wish.Model, error)
	ListPartnerWishes(ctx context.Context, viewerProfileID uint) ([]wish.Model, error)
	ListSharedWishes(ctx context.Context) ([]wish.Model, error)
	UpdateTitle(ctx context.Context, wishID uint, actorID uint, newTitle string) (*wish.Model, error)
	UpdateDescription(ctx context.Context, wishID uint, actorID uint, newDesc string) (*wish.Model, error)
	UpdatePrice(ctx context.Context, wishID uint, actorID uint, newPrice *money.Money) (*wish.Model, error)
	UpdateLinks(ctx context.Context, wishID uint, actorID uint, rawLinks []string) (*wish.Model, error)
	AddPhoto(ctx context.Context, wishID uint, actorID uint, fileID string) (*wish.Model, error)
	UpdatePhotos(ctx context.Context, wishID uint, actorID uint, fileIDs []string) (*wish.Model, error)
	UpdateType(ctx context.Context, wishID uint, actorID uint, newType wish.Type) (*wish.Model, error)
	Archive(ctx context.Context, wishID uint, actorID uint) error
	Reserve(ctx context.Context, wishID uint, actorID uint) (*wish.Model, error)
	Unreserve(ctx context.Context, wishID uint, actorID uint) (*wish.Model, error)
	TogglePriority(ctx context.Context, wishID uint, actorID uint) (*wish.Model, error)
}

type WishSavingLookup interface {
	GetForWish(ctx context.Context, w *wish.Model, viewerID uint) (*saving.Model, []saving.Contribution, error)
}

type AuthorLookup interface {
	GetByID(ctx context.Context, id uint) (*profile.Model, error)
}

type WishHandler struct {
	srv      WishService
	savings  WishSavingLookup
	profiles AuthorLookup
	states   *state.Store
	logger   *zap.Logger
}

func NewWishHandler(
	srv WishService,
	savings WishSavingLookup,
	profiles AuthorLookup,
	states *state.Store,
	logger *zap.Logger,
) *WishHandler {
	return &WishHandler{
		srv:      srv,
		savings:  savings,
		profiles: profiles,
		states:   states,
		logger:   logger,
	}
}

// RegisterSteps подключает обработчики пошагового ввода и редактирования желаний в DefaultHandler.
func (h *WishHandler) RegisterSteps(def *DefaultHandler) {
	def.RegisterStep(StepWishTitle, h.onTitleInput)
	def.RegisterStep(StepWishDescription, h.onDescriptionInput)
	def.RegisterStep(StepWishPrice, h.onPriceInput)
	def.RegisterStep(StepWishLinks, h.onLinksInput)
	def.RegisterStep(StepWishPhoto, h.onPhotoInput)
	def.RegisterStep(StepWishType, h.onTypeTextFallback)

	def.RegisterStep(StepWishEditTitle, h.onEditTitleInput)
	def.RegisterStep(StepWishEditDesc, h.onEditDescInput)
	def.RegisterStep(StepWishEditPrice, h.onEditPriceInput)
	def.RegisterStep(StepWishEditLinks, h.onEditLinksInput)
	def.RegisterStep(StepWishEditPhoto, h.onEditPhotoInput)
}

// StartCreate запускает диалог добавления нового желания.
func (h *WishHandler) StartCreate(ctx context.Context, b *bot.Bot, update *models.Update) {
	user, chatID, ok := tgctx.ExtractUser(update)
	if !ok || chatID == 0 {
		return
	}

	if update.CallbackQuery != nil {
		h.answerCallback(ctx, b, update.CallbackQuery.ID)
	}

	h.states.Set(user.ID, StepWishTitle, &wishDraft{})

	_, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID:      chatID,
		Text:        "🎁 Добавим подарок\n\nНазвание · 1 из 6\nКакой подарок вы хотите? Например: «Беспроводные наушники».\n\nДостаточно названия — остальные детали можно пропустить и добавить позже.",
		ReplyMarkup: keyboard.WishCancel(),
	})
	if err != nil {
		h.logger.Error("failed to start wish creation prompt", zap.Error(err))
	}
}

// CancelCreate отменяет активный диалог добавления или редактирования.
func (h *WishHandler) CancelCreate(ctx context.Context, b *bot.Bot, update *models.Update) {
	user, chatID, ok := tgctx.ExtractUser(update)
	if !ok {
		return
	}
	h.states.Clear(user.ID)

	if cb := update.CallbackQuery; cb != nil {
		_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            "Отменено",
		})
		if cb.Message.Message != nil {
			_, _ = b.EditMessageText(ctx, &bot.EditMessageTextParams{
				ChatID:    cb.Message.Message.Chat.ID,
				MessageID: cb.Message.Message.ID,
				Text:      "❌ Действие отменено.",
			})
			return
		}
	}

	if chatID != 0 {
		_, _ = b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID:      chatID,
			Text:        "Действие отменено.",
			ReplyMarkup: keyboard.MainMenu(),
		})
	}
}

func (h *WishHandler) OnSkipDescription(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}
	defer h.answerCallback(ctx, b, cb.ID)

	draft, chatID, ok := h.requireDraftAtStep(ctx, b, update, StepWishDescription)
	if !ok {
		return
	}

	h.removeStepButtons(ctx, b, cb, "Описание: пропущено")
	h.states.Set(cb.From.ID, StepWishPrice, draft)
	h.promptPrice(ctx, b, chatID)
}

func (h *WishHandler) OnSkipPrice(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}
	defer h.answerCallback(ctx, b, cb.ID)

	draft, chatID, ok := h.requireDraftAtStep(ctx, b, update, StepWishPrice)
	if !ok {
		return
	}

	h.removeStepButtons(ctx, b, cb, "Цена: не указана")
	h.states.Set(cb.From.ID, StepWishLinks, draft)
	h.promptLinks(ctx, b, chatID)
}

func (h *WishHandler) OnSkipLinks(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}
	defer h.answerCallback(ctx, b, cb.ID)

	draft, chatID, ok := h.requireDraftAtStep(ctx, b, update, StepWishLinks)
	if !ok {
		return
	}

	h.removeStepButtons(ctx, b, cb, "Ссылки: пропущены")
	h.states.Set(cb.From.ID, StepWishPhoto, draft)
	h.promptPhoto(ctx, b, chatID, len(draft.PhotoFileIDs))
}

func (h *WishHandler) OnSelectType(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}
	defer h.answerCallback(ctx, b, cb.ID)

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return
	}

	draft, chatID, ok := h.requireDraftAtStep(ctx, b, update, StepWishType)
	if !ok {
		return
	}

	rawType := strings.TrimPrefix(cb.Data, keyboard.PrefixWishCreateType)
	wishType, err := wish.ParseType(rawType)
	if err != nil || wishType == wish.Inactive {
		return
	}

	created, err := h.srv.CreateWish(ctx, wish.CreateWishParams{
		CreatedBy:     prof.ID,
		Title:         draft.Title,
		Description:   draft.Description,
		ExternalLinks: draft.ExternalLinks,
		PhotoFileIDs:  draft.PhotoFileIDs,
		Price:         draft.Price,
		Type:          wishType,
	})

	if err != nil {
		h.logger.Error("failed to create wish", zap.Uint("profile_id", prof.ID), zap.Error(err))
		if chatID != 0 {
			_, _ = b.SendMessage(ctx, &bot.SendMessageParams{
				ChatID:      chatID,
				Text:        "Не удалось сохранить подарок. Черновик не потерян — выберите, кому показать подарок, чтобы повторить.",
				ReplyMarkup: keyboard.WishSelectType(),
			})
		}
		return
	}
	h.states.Clear(cb.From.ID)

	origin := keyboard.OriginMy
	if created.Type == wish.Shared {
		origin = keyboard.OriginShared
	}

	cardText, markup := h.buildWishCardView(ctx, created, prof.ID, origin, 0, "✅ Желание сохранено!\n\n")
	_, msgID := extractCallbackMessageTarget(cb)
	h.sendOrEdit(ctx, b, chatID, msgID, cardText, markup)
}

// ShowMyWishes показывает список собственных желаний пользователя.
func (h *WishHandler) ShowMyWishes(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update.Message == nil {
		return
	}
	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return
	}
	h.renderWishList(ctx, b, update.Message.Chat.ID, 0, prof.ID, keyboard.OriginMy, 0)
}

// ShowPartnerWishes показывает список публичных желаний партнёра.
func (h *WishHandler) ShowPartnerWishes(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update.Message == nil {
		return
	}
	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return
	}
	h.renderWishList(ctx, b, update.Message.Chat.ID, 0, prof.ID, keyboard.OriginPartner, 0)
}

// ShowSharedWishes показывает список общих (Shared) желаний пары.
func (h *WishHandler) ShowSharedWishes(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update.Message == nil {
		return
	}
	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return
	}
	h.renderWishList(ctx, b, update.Message.Chat.ID, 0, prof.ID, keyboard.OriginShared, 0)
}

// OnWishPage обрабатывает пагинацию и возврат в список (wish:page:<origin>:<page>).
func (h *WishHandler) OnWishPage(ctx context.Context, b *bot.Bot, update *models.Update) {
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

	rest := strings.TrimPrefix(cb.Data, keyboard.PrefixWishPage)
	parts := strings.Split(rest, ":")
	if len(parts) < 2 {
		return
	}
	origin := parts[0]
	page, _ := strconv.Atoi(parts[1])

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	h.renderWishList(ctx, b, chatID, msgID, prof.ID, origin, page)
}

// OnViewWish открывает карточку желания (wish:view:<origin>:<wishID>:<page>).
func (h *WishHandler) OnViewWish(ctx context.Context, b *bot.Bot, update *models.Update) {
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

	origin, wishID, page, ok := parseOriginWishPage(cb.Data, keyboard.PrefixWishView)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	item, err := h.srv.GetForViewer(ctx, wishID, prof.ID)
	if err != nil {
		h.handleWishCallbackError(ctx, b, cb.ID, err)
		return
	}
	h.answerCallback(ctx, b, cb.ID)

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}

	text, markup := h.buildWishCardView(ctx, item, prof.ID, origin, page, "")
	h.sendOrEdit(ctx, b, chatID, msgID, text, markup)
}

// OnTogglePriority переключает приоритет/актуальность общего желания.
func (h *WishHandler) OnTogglePriority(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	origin, wishID, page, ok := parseOriginWishPage(cb.Data, keyboard.PrefixWishPriority)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	item, err := h.srv.TogglePriority(ctx, wishID, prof.ID)
	if err != nil {
		h.handleWishCallbackError(ctx, b, cb.ID, err)
		return
	}

	toast := "Снят приоритет"
	if item.IsPriority {
		toast = "🔥 Подарок отмечен как актуальный! Партнёр увидит это."
	}
	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            toast,
	})

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	text, markup := h.buildWishCardView(ctx, item, prof.ID, origin, page, "")
	h.sendOrEdit(ctx, b, chatID, msgID, text, markup)
}

// OnToggleReserve бронирует или снимает бронь с публичного желания партнёра.
func (h *WishHandler) OnToggleReserve(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	origin, wishID, page, ok := parseOriginWishPage(cb.Data, keyboard.PrefixWishReserve)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	current, err := h.srv.GetForViewer(ctx, wishID, prof.ID)
	if err != nil {
		h.handleWishCallbackError(ctx, b, cb.ID, err)
		return
	}

	var (
		updated *wish.Model
		toast   string
	)
	if current.IsReservedBy(prof.ID) {
		updated, err = h.srv.Unreserve(ctx, wishID, prof.ID)
		toast = "Бронь снята"
	} else {
		updated, err = h.srv.Reserve(ctx, wishID, prof.ID)
		toast = "📌 Подарок забронирован за вами"
	}
	if err != nil {
		h.handleWishCallbackError(ctx, b, cb.ID, err)
		return
	}

	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            toast,
	})

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	text, markup := h.buildWishCardView(ctx, updated, prof.ID, origin, page, "")
	h.sendOrEdit(ctx, b, chatID, msgID, text, markup)
}

// OnEditMenu открывает меню выбора поля для редактирования желания.
func (h *WishHandler) OnEditMenu(ctx context.Context, b *bot.Bot, update *models.Update) {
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

	origin, wishID, page, ok := parseOriginWishPage(cb.Data, keyboard.PrefixWishEditMenu)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	item, err := h.srv.GetForViewer(ctx, wishID, prof.ID)
	if err != nil {
		h.handleWishCallbackError(ctx, b, cb.ID, err)
		return
	}
	if !wish.CanEdit(item, prof.ID) {
		_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
			CallbackQueryID: cb.ID,
			Text:            "Редактирование недоступно",
			ShowAlert:       true,
		})
		return
	}
	h.answerCallback(ctx, b, cb.ID)

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}

	text := fmt.Sprintf("✏️ Редактирование «%s»\nВыберите, какое поле нужно изменить:", item.Title)
	h.sendOrEdit(ctx, b, chatID, msgID, text, keyboard.WishEditMenu(item, prof.ID, origin, page))
}

// OnEditField запускает редактирование выбранного поля (wish:ef:<field>:<origin>:<wishID>:<page>).
func (h *WishHandler) OnEditField(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	field, origin, wishID, page, ok := parseActionOriginWishPage(cb.Data, keyboard.PrefixWishEditField)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	item, err := h.srv.GetForViewer(ctx, wishID, prof.ID)
	if err != nil {
		h.handleWishCallbackError(ctx, b, cb.ID, err)
		return
	}
	if !wish.CanEdit(item, prof.ID) {
		h.answerCallback(ctx, b, cb.ID)
		return
	}
	h.answerCallback(ctx, b, cb.ID)

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}

	suffix := fmt.Sprintf("%s:%d:%d", origin, wishID, page)
	backToEdit := keyboard.PrefixWishEditMenu + suffix
	editCtx := wishEditContext{WishID: wishID, Origin: origin, Page: page}

	switch field {
	case "title":
		h.states.Set(cb.From.ID, StepWishEditTitle, editCtx)
		h.sendOrEdit(ctx, b, chatID, msgID,
			fmt.Sprintf("Текущее название: %s\n\nОтправьте новое название (до 128 символов):", item.Title),
			keyboard.WishEditPromptCancel("", backToEdit),
		)
	case "desc":
		h.states.Set(cb.From.ID, StepWishEditDesc, editCtx)
		clearCb := keyboard.PrefixWishEditClear + "desc:" + suffix
		h.sendOrEdit(ctx, b, chatID, msgID,
			"Отправьте новое описание (до 2048 символов) или очистите поле:",
			keyboard.WishEditPromptCancel(clearCb, backToEdit),
		)
	case "price":
		h.states.Set(cb.From.ID, StepWishEditPrice, editCtx)
		clearCb := keyboard.PrefixWishEditClear + "price:" + suffix
		h.sendOrEdit(ctx, b, chatID, msgID,
			"Отправьте новую цену в целых рублях (например: 3500) или очистите поле:",
			keyboard.WishEditPromptCancel(clearCb, backToEdit),
		)
	case "links":
		h.states.Set(cb.From.ID, StepWishEditLinks, editCtx)
		clearCb := keyboard.PrefixWishEditClear + "links:" + suffix
		h.sendOrEdit(ctx, b, chatID, msgID,
			"Отправьте новые ссылки (через пробел или с новой строки) или очистите поле:",
			keyboard.WishEditPromptCancel(clearCb, backToEdit),
		)
	case "photo":
		h.states.Set(cb.From.ID, StepWishEditPhoto, editCtx)
		h.sendOrEdit(ctx, b, chatID, msgID,
			fmt.Sprintf("Фото подарка: %d из %d.\n\nОтправьте фото по одному или альбомом через скрепку → «Фото». Новые фото добавятся к существующим и сохранятся сразу. После загрузки нажмите «Готово».", len(item.Photos()), wish.MaxPhotos),
			keyboard.WishPhotoEdit(origin, wishID, page),
		)
	case "type":
		if item.CreatedBy != prof.ID {
			return
		}
		h.sendOrEdit(ctx, b, chatID, msgID,
			"Выберите, кто увидит подарок:",
			keyboard.WishEditTypeSelect(origin, wishID, page),
		)
	}
}

// OnEditClear очищает опциональное поле желания (описание, цену или ссылки).
func (h *WishHandler) OnEditClear(ctx context.Context, b *bot.Bot, update *models.Update) {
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

	field, origin, wishID, page, ok := parseActionOriginWishPage(cb.Data, keyboard.PrefixWishEditClear)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	var (
		updated *wish.Model
		err     error
	)
	switch field {
	case "desc":
		updated, err = h.srv.UpdateDescription(ctx, wishID, prof.ID, "")
	case "price":
		updated, err = h.srv.UpdatePrice(ctx, wishID, prof.ID, nil)
	case "links":
		updated, err = h.srv.UpdateLinks(ctx, wishID, prof.ID, nil)
	case "photo":
		updated, err = h.srv.UpdatePhotos(ctx, wishID, prof.ID, nil)
	default:
		h.answerCallback(ctx, b, cb.ID)
		return
	}
	if err != nil {
		h.handleWishCallbackError(ctx, b, cb.ID, err)
		return
	}

	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            "Поле очищено",
	})

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	text, markup := h.buildWishCardView(ctx, updated, prof.ID, origin, page, "✅ Изменения сохранены!\n\n")
	h.sendOrEdit(ctx, b, chatID, msgID, text, markup)
}

// OnEditType сохраняет выбранный тип видимости желания.
func (h *WishHandler) OnEditType(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	rawType, origin, wishID, page, ok := parseActionOriginWishPage(cb.Data, keyboard.PrefixWishEditType)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	newType, err := wish.ParseType(rawType)
	if err != nil {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	updated, err := h.srv.UpdateType(ctx, wishID, prof.ID, newType)
	if err != nil {
		h.handleWishCallbackError(ctx, b, cb.ID, err)
		return
	}

	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            "Тип видимости обновлён",
	})

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	text, markup := h.buildWishCardView(ctx, updated, prof.ID, origin, page, "✅ Тип обновлён!\n\n")
	h.sendOrEdit(ctx, b, chatID, msgID, text, markup)
}

// OnDeleteAsk запрашивает подтверждение удаления (архивации) желания.
func (h *WishHandler) OnDeleteAsk(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}
	defer h.answerCallback(ctx, b, cb.ID)

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return
	}

	origin, wishID, page, ok := parseOriginWishPage(cb.Data, keyboard.PrefixWishDeleteAsk)
	if !ok {
		return
	}

	item, err := h.srv.GetForViewer(ctx, wishID, prof.ID)
	if err != nil || item.CreatedBy != prof.ID {
		return
	}

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}

	h.sendOrEdit(ctx, b, chatID, msgID,
		fmt.Sprintf("Удалить желание «%s»?", item.Title),
		keyboard.WishDeleteConfirm(origin, wishID, page),
	)
}

// OnDeleteConfirm архивирует желание и возвращает к списку.
func (h *WishHandler) OnDeleteConfirm(ctx context.Context, b *bot.Bot, update *models.Update) {
	cb := update.CallbackQuery
	if cb == nil {
		return
	}

	prof, ok := tgctx.Profile(ctx)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	origin, wishID, page, ok := parseOriginWishPage(cb.Data, keyboard.PrefixWishDeleteOk)
	if !ok {
		h.answerCallback(ctx, b, cb.ID)
		return
	}

	if err := h.srv.Archive(ctx, wishID, prof.ID); err != nil {
		h.handleWishCallbackError(ctx, b, cb.ID, err)
		return
	}

	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: cb.ID,
		Text:            "Желание удалено",
	})

	chatID, msgID := extractCallbackMessageTarget(cb)
	if chatID == 0 {
		return
	}
	h.renderWishList(ctx, b, chatID, msgID, prof.ID, origin, page)
}

func (h *WishHandler) OnNoop(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update.CallbackQuery != nil {
		h.answerCallback(ctx, b, update.CallbackQuery.ID)
	}
}

// --- Обработчики текстового ввода при создании ---

func (h *WishHandler) onTitleInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	draft, ok := entry.Data.(*wishDraft)
	if !ok || draft == nil {
		draft = &wishDraft{}
	}

	title := strings.TrimSpace(update.Message.Text)
	if title == "" || utf8.RuneCountInString(title) > wish.MaxTitleLen {
		_, _ = b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID:      update.Message.Chat.ID,
			Text:        "Название не должно быть пустым и длиннее 128 символов. Попробуйте ещё раз:",
			ReplyMarkup: keyboard.WishCancel(),
		})
		return
	}

	draft.Title = title
	h.states.Set(update.Message.From.ID, StepWishDescription, draft)

	_, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID:      update.Message.Chat.ID,
		Text:        "Описание · 2 из 6\n\nКакой цвет, размер или модель нужны? Можно пропустить.\n\nЕсли деталей пока нет, нажмите «Перейти к сохранению».",
		ReplyMarkup: keyboard.WishSkipOrCancel(keyboard.CbWishSkipDesc),
	})
	if err != nil {
		h.logger.Error("failed to send wish description prompt", zap.Error(err))
	}
}

func (h *WishHandler) onDescriptionInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	draft, ok := entry.Data.(*wishDraft)
	if !ok || draft == nil {
		h.states.Clear(update.Message.From.ID)
		return
	}

	desc := strings.TrimSpace(update.Message.Text)
	if utf8.RuneCountInString(desc) > wish.MaxDescriptionLen {
		_, _ = b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID:      update.Message.Chat.ID,
			Text:        "Описание слишком длинное (максимум 2048 символов). Сократите текст или нажмите «Пропустить»:",
			ReplyMarkup: keyboard.WishSkipOrCancel(keyboard.CbWishSkipDesc),
		})
		return
	}

	draft.Description = desc
	h.states.Set(update.Message.From.ID, StepWishPrice, draft)
	h.promptPrice(ctx, b, update.Message.Chat.ID)
}

func (h *WishHandler) onPriceInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	draft, ok := entry.Data.(*wishDraft)
	if !ok || draft == nil {
		h.states.Clear(update.Message.From.ID)
		return
	}

	cleaned := strings.ReplaceAll(strings.TrimSpace(update.Message.Text), " ", "")
	rub, err := strconv.ParseInt(cleaned, 10, 64)
	if err != nil || rub < 0 {
		_, _ = b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID:      update.Message.Chat.ID,
			Text:        "Введите целое неотрицательное число в рублях (например: 3500) или нажмите «Пропустить»:",
			ReplyMarkup: keyboard.WishSkipOrCancel(keyboard.CbWishSkipPrice),
		})
		return
	}

	price := money.FromRubles(rub)
	draft.Price = &price
	h.states.Set(update.Message.From.ID, StepWishLinks, draft)
	h.promptLinks(ctx, b, update.Message.Chat.ID)
}

func (h *WishHandler) onLinksInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	draft, ok := entry.Data.(*wishDraft)
	if !ok || draft == nil {
		h.states.Clear(update.Message.From.ID)
		return
	}

	fields, badLink := parseAndValidateLinks(update.Message.Text)
	if len(fields) == 0 || badLink != "" {
		msg := "Отправьте корректную ссылку (http:// или https://) или нажмите «Пропустить»:"
		if badLink != "" {
			msg = fmt.Sprintf("Некорректная ссылка: %s\nСсылка должна начинаться с http:// или https://. Попробуйте ещё раз:", badLink)
		}
		_, _ = b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID:      update.Message.Chat.ID,
			Text:        msg,
			ReplyMarkup: keyboard.WishSkipOrCancel(keyboard.CbWishSkipLinks),
		})
		return
	}

	draft.ExternalLinks = fields
	h.states.Set(update.Message.From.ID, StepWishPhoto, draft)
	h.promptPhoto(ctx, b, update.Message.Chat.ID, len(draft.PhotoFileIDs))
}

func (h *WishHandler) onTypeTextFallback(ctx context.Context, b *bot.Bot, update *models.Update, _ state.Entry) {
	h.promptType(ctx, b, update.Message.Chat.ID)
}

// --- Обработчики текстового ввода при редактировании ---

func (h *WishHandler) onEditTitleInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	ec, prof, ok := h.extractEditSession(ctx, update, entry)
	if !ok {
		return
	}

	updated, err := h.srv.UpdateTitle(ctx, ec.WishID, prof.ID, update.Message.Text)
	if err != nil {
		_, _ = b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID: update.Message.Chat.ID,
			Text:   "Название должно быть от 1 до 128 символов. Попробуйте ещё раз:",
		})
		return
	}

	h.states.Clear(update.Message.From.ID)
	text, markup := h.buildWishCardView(ctx, updated, prof.ID, ec.Origin, ec.Page, "✅ Название обновлено!\n\n")
	h.sendOrEdit(ctx, b, update.Message.Chat.ID, 0, text, markup)
}

func (h *WishHandler) onEditDescInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	ec, prof, ok := h.extractEditSession(ctx, update, entry)
	if !ok {
		return
	}

	updated, err := h.srv.UpdateDescription(ctx, ec.WishID, prof.ID, update.Message.Text)
	if err != nil {
		_, _ = b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID: update.Message.Chat.ID,
			Text:   "Описание слишком длинное (до 2048 символов). Попробуйте ещё раз:",
		})
		return
	}

	h.states.Clear(update.Message.From.ID)
	text, markup := h.buildWishCardView(ctx, updated, prof.ID, ec.Origin, ec.Page, "✅ Описание обновлено!\n\n")
	h.sendOrEdit(ctx, b, update.Message.Chat.ID, 0, text, markup)
}

func (h *WishHandler) onEditPriceInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	ec, prof, ok := h.extractEditSession(ctx, update, entry)
	if !ok {
		return
	}

	cleaned := strings.ReplaceAll(strings.TrimSpace(update.Message.Text), " ", "")
	rub, err := strconv.ParseInt(cleaned, 10, 64)
	if err != nil || rub < 0 {
		_, _ = b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID: update.Message.Chat.ID,
			Text:   "Введите целое неотрицательное число в рублях (например: 3500):",
		})
		return
	}

	price := money.FromRubles(rub)
	updated, err := h.srv.UpdatePrice(ctx, ec.WishID, prof.ID, &price)
	if err != nil {
		h.states.Clear(update.Message.From.ID)
		return
	}

	h.states.Clear(update.Message.From.ID)
	text, markup := h.buildWishCardView(ctx, updated, prof.ID, ec.Origin, ec.Page, "✅ Цена обновлена!\n\n")
	h.sendOrEdit(ctx, b, update.Message.Chat.ID, 0, text, markup)
}

func (h *WishHandler) onEditLinksInput(ctx context.Context, b *bot.Bot, update *models.Update, entry state.Entry) {
	ec, prof, ok := h.extractEditSession(ctx, update, entry)
	if !ok {
		return
	}

	fields, badLink := parseAndValidateLinks(update.Message.Text)
	if len(fields) == 0 || badLink != "" {
		_, _ = b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID: update.Message.Chat.ID,
			Text:   "Отправьте корректные ссылки, начинающиеся с http:// или https://:",
		})
		return
	}

	updated, err := h.srv.UpdateLinks(ctx, ec.WishID, prof.ID, fields)
	if err != nil {
		h.states.Clear(update.Message.From.ID)
		return
	}

	h.states.Clear(update.Message.From.ID)
	text, markup := h.buildWishCardView(ctx, updated, prof.ID, ec.Origin, ec.Page, "✅ Ссылки обновлены!\n\n")
	h.sendOrEdit(ctx, b, update.Message.Chat.ID, 0, text, markup)
}

// --- Рендеринг и хелперы ---

func (h *WishHandler) renderWishList(
	ctx context.Context,
	b *bot.Bot,
	chatID int64,
	editMsgID int,
	viewerID uint,
	origin string,
	page int,
) {
	var (
		items   []wish.Model
		err     error
		text    string
		showAdd bool
	)

	switch origin {
	case keyboard.OriginPartner:
		items, err = h.srv.ListPartnerWishes(ctx, viewerID)
		if len(items) == 0 {
			text = "💝 У партнёра пока нет публичных личных желаний."
		} else {
			text = fmt.Sprintf("💝 Желания партнёра (%d):\n📌 — забронировано вами", len(items))
		}
	case keyboard.OriginShared:
		items, err = h.srv.ListSharedWishes(ctx)
		showAdd = true
		if len(items) == 0 {
			text = "🤝 Общих желаний пока нет.\nДобавьте подарок и при сохранении выберите «🤝 Для нас двоих»."
		} else {
			text = fmt.Sprintf("🤝 Общие желания (%d):\n🔥 — актуальные (приоритетные) подарки", len(items))
		}
	default:
		origin = keyboard.OriginMy
		items, err = h.srv.ListMyWishes(ctx, viewerID)
		showAdd = true
		if len(items) == 0 {
			text = "🎁 У вас пока нет сохранённых желаний.\nНажмите «➕ Добавить желание», чтобы создать первое!"
		} else {
			text = fmt.Sprintf("🎁 Ваши желания (%d):\nВыберите подарок для просмотра или редактирования:", len(items))
		}
	}

	if err != nil {
		h.logger.Error("failed to list wishes", zap.String("origin", origin), zap.Error(err))
		_, _ = b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID: chatID,
			Text:   "Не удалось загрузить список желаний.",
		})
		return
	}

	markup, _ := keyboard.WishList(items, origin, viewerID, page, showAdd)
	h.sendOrEdit(ctx, b, chatID, editMsgID, text, markup)
}

func (h *WishHandler) buildWishCardView(
	ctx context.Context,
	w *wish.Model,
	viewerID uint,
	origin string,
	page int,
	prefixText string,
) (string, *models.InlineKeyboardMarkup) {
	var (
		sav      *saving.Model
		contribs []saving.Contribution
	)
	if h.savings != nil {
		sav, contribs, _ = h.savings.GetForWish(ctx, w, viewerID)
	}

	text := prefixText + h.formatWishCard(ctx, w, viewerID, sav, contribs)
	markup := keyboard.WishCard(keyboard.WishCardActions{
		Wish:       w,
		ViewerID:   viewerID,
		Origin:     origin,
		Page:       page,
		ActiveSave: sav,
	})
	return text, markup
}

func (h *WishHandler) formatWishCard(
	ctx context.Context,
	w *wish.Model,
	viewerID uint,
	sav *saving.Model,
	contribs []saving.Contribution,
) string {
	var sb strings.Builder
	if w.Type == wish.Shared && w.IsPriority {
		sb.WriteString("🔥 ")
	} else {
		sb.WriteString("🎁 ")
	}
	sb.WriteString(w.Title)
	sb.WriteString("\n")

	if (w.CreatedBy != viewerID || w.Type == wish.Shared) && h.profiles != nil {
		if author, err := h.profiles.GetByID(ctx, w.CreatedBy); err == nil && author != nil {
			sb.WriteString("\n👤 Автор: ")
			sb.WriteString(author.Name)
		}
	}

	sb.WriteString("\n💰 Цена: ")
	if w.Price != nil {
		sb.WriteString(w.Price.String())
	} else {
		sb.WriteString("не указана")
	}

	if w.CreatedBy == viewerID || w.Type == wish.Shared {
		sb.WriteString("\n👁 Кто видит: ")
		switch w.Type {
		case wish.Private:
			sb.WriteString("🔒 Только мне")
		case wish.Shared:
			sb.WriteString("🤝 Для нас двоих")
		default:
			sb.WriteString("💝 Видно партнёру")
		}
	}

	// Актуальность (для Shared желаний — видна обоим партнёрам)
	if w.Type == wish.Shared && w.IsPriority {
		sb.WriteString("\n🔥 Статус: Актуальное / приоритетное")
		if w.PriorityBy != nil && h.profiles != nil {
			if p, err := h.profiles.GetByID(ctx, *w.PriorityBy); err == nil && p != nil {
				sb.WriteString(fmt.Sprintf(" (отметил(а): %s)", p.Name))
			}
		}
	}

	// Бронь (для Public желаний показывается ТОЛЬКО не автору, чтобы сохранить сюрприз)
	if w.Type == wish.Public && w.CreatedBy != viewerID {
		sb.WriteString("\n📌 Бронь: ")
		switch {
		case w.ReservedBy == nil:
			sb.WriteString("свободно")
		case *w.ReservedBy == viewerID:
			sb.WriteString("забронировано вами")
		default:
			sb.WriteString("забронировано другим пользователем")
		}
	}

	if w.Description != "" {
		sb.WriteString("\n\n📝 Описание:\n")
		sb.WriteString(w.Description)
	}

	if len(w.ExternalLinks) > 0 {
		sb.WriteString("\n\n🔗 Ссылки:")
		for _, link := range w.ExternalLinks {
			sb.WriteString("\n• ")
			sb.WriteString(link)
		}
	}

	// Сводка по копилке (если доступна текущему зрителю)
	if sav != nil && sav.Status != saving.StatusCancelled {
		pct := sav.ProgressPercent()
		sb.WriteString("\n\n🐷 Копилка: ")
		if sav.Status == saving.StatusCompleted {
			sb.WriteString("✅ Подарок куплен\n")
		} else {
			sb.WriteString(fmt.Sprintf("%s %d%%\n", keyboard.ProgressBar(pct, 10), pct))
		}
		sb.WriteString(fmt.Sprintf("Накоплено: %s из %s", sav.SavedAmount.String(), sav.TargetAmount.String()))
		if sav.IsShared && len(contribs) > 0 {
			for _, c := range contribs {
				name := fmt.Sprintf("Профиль #%d", c.ProfileID)
				if h.profiles != nil {
					if p, err := h.profiles.GetByID(ctx, c.ProfileID); err == nil && p != nil {
						name = p.Name
					}
				}
				sb.WriteString(fmt.Sprintf("\n  • %s: %s", name, c.Amount.String()))
			}
		}
	}

	return sb.String()
}

func (h *WishHandler) promptPrice(ctx context.Context, b *bot.Bot, chatID int64) {
	_, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID:      chatID,
		Text:        "Цена · 3 из 6\n\nСколько примерно стоит подарок? Введите целые рубли, например: 2500.\n\nЕсли цена неизвестна, нажмите «Пропустить».",
		ReplyMarkup: keyboard.WishSkipOrCancel(keyboard.CbWishSkipPrice),
	})
	if err != nil {
		h.logger.Error("failed to send wish price prompt", zap.Error(err))
	}
}

func (h *WishHandler) promptLinks(ctx context.Context, b *bot.Bot, chatID int64) {
	_, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID:      chatID,
		Text:        "Ссылки · 4 из 6\n\nГде найти подарок? Отправьте ссылку на магазин. Несколько ссылок — каждую с новой строки.\n\nСсылок нет? Нажмите «Пропустить».",
		ReplyMarkup: keyboard.WishSkipOrCancel(keyboard.CbWishSkipLinks),
	})
	if err != nil {
		h.logger.Error("failed to send wish links prompt", zap.Error(err))
	}
}

func (h *WishHandler) promptType(ctx context.Context, b *bot.Bot, chatID int64) {
	_, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID:      chatID,
		Text:        "Кто увидит подарок? · 6 из 6\n\n💝 Видно партнёру — идея подарка для вас.\n🤝 Для нас двоих — общий подарок, можно копить вместе.\n🔒 Только мне — личная заметка, партнёр её не увидит.\n\nНажмите вариант, чтобы сохранить:",
		ReplyMarkup: keyboard.WishSelectType(),
	})
	if err != nil {
		h.logger.Error("failed to send wish type prompt", zap.Error(err))
	}
}

func (h *WishHandler) sendOrEdit(
	ctx context.Context,
	b *bot.Bot,
	chatID int64,
	editMsgID int,
	text string,
	markup models.ReplyMarkup,
) {
	noPreview := &models.LinkPreviewOptions{IsDisabled: bot.True()}
	if editMsgID != 0 {
		_, err := b.EditMessageText(ctx, &bot.EditMessageTextParams{
			ChatID:             chatID,
			MessageID:          editMsgID,
			Text:               text,
			LinkPreviewOptions: noPreview,
			ReplyMarkup:        markup,
		})
		if err == nil {
			return
		}
		h.logger.Debug("fallback from EditMessageText to SendMessage", zap.Error(err))
	}

	_, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID:             chatID,
		Text:               text,
		LinkPreviewOptions: noPreview,
		ReplyMarkup:        markup,
	})
	if err != nil {
		h.logger.Error("failed to send wish message", zap.Error(err))
	}
}

func (h *WishHandler) requireDraftAtStep(
	ctx context.Context,
	b *bot.Bot,
	update *models.Update,
	expected ...state.Step,
) (*wishDraft, int64, bool) {
	user, chatID, ok := tgctx.ExtractUser(update)
	if !ok {
		return nil, 0, false
	}

	entry, exists := h.states.Get(user.ID)
	if !exists || !slices.Contains(expected, entry.Step) {
		if update.CallbackQuery != nil {
			_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
				CallbackQueryID: update.CallbackQuery.ID,
				Text:            "Этот шаг уже неактуален",
			})
		}
		return nil, chatID, false
	}

	draft, ok := entry.Data.(*wishDraft)
	if !ok || draft == nil {
		h.states.Clear(user.ID)
		return nil, chatID, false
	}
	return draft, chatID, true
}

func (h *WishHandler) extractEditSession(
	ctx context.Context,
	update *models.Update,
	entry state.Entry,
) (wishEditContext, *profile.Model, bool) {
	prof, ok := tgctx.Profile(ctx)
	if !ok {
		return wishEditContext{}, nil, false
	}
	ec, ok := entry.Data.(wishEditContext)
	if !ok || ec.WishID == 0 {
		h.states.Clear(update.Message.From.ID)
		return wishEditContext{}, nil, false
	}
	return ec, prof, true
}

func (h *WishHandler) handleWishCallbackError(ctx context.Context, b *bot.Bot, callbackID string, err error) {
	msg := "Произошла ошибка"
	switch {
	case errors.Is(err, wish.ErrWishNotFound), errors.Is(err, wish.ErrAccessDenied):
		msg = "Желание не найдено или недоступно"
	case errors.Is(err, wish.ErrAlreadyReserved):
		msg = "Подарок уже забронирован другим пользователем"
	case errors.Is(err, wish.ErrPriorityOnlyForShared):
		msg = "Приоритет доступен только для общих желаний"
	default:
		h.logger.Error("wish callback error", zap.Error(err))
	}
	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: callbackID,
		Text:            msg,
		ShowAlert:       true,
	})
}

func (h *WishHandler) removeStepButtons(ctx context.Context, b *bot.Bot, cb *models.CallbackQuery, suffix string) {
	if cb.Message.Message == nil {
		return
	}
	newText := cb.Message.Message.Text
	if suffix != "" {
		newText = newText + "\n\n✓ " + suffix
	}
	_, _ = b.EditMessageText(ctx, &bot.EditMessageTextParams{
		ChatID:    cb.Message.Message.Chat.ID,
		MessageID: cb.Message.Message.ID,
		Text:      newText,
	})
}

func (h *WishHandler) answerCallback(ctx context.Context, b *bot.Bot, callbackID string) {
	_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: callbackID,
	})
}

func extractCallbackMessageTarget(cb *models.CallbackQuery) (chatID int64, msgID int) {
	if cb.Message.Message != nil {
		return cb.Message.Message.Chat.ID, cb.Message.Message.ID
	}
	if cb.Message.InaccessibleMessage != nil {
		return cb.Message.InaccessibleMessage.Chat.ID, 0
	}
	return cb.From.ID, 0
}

// parseOriginWishPage разбирает "<prefix><origin>:<wishID>:<page>"
func parseOriginWishPage(data string, prefix string) (origin string, wishID uint, page int, ok bool) {
	rest := strings.TrimPrefix(data, prefix)
	parts := strings.Split(rest, ":")
	if len(parts) < 2 {
		return "", 0, 0, false
	}
	id64, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil || id64 == 0 {
		return "", 0, 0, false
	}
	if len(parts) > 2 {
		page, _ = strconv.Atoi(parts[2])
	}
	return parts[0], uint(id64), page, true
}

// parseActionOriginWishPage разбирает "<prefix><action>:<origin>:<wishID>:<page>"
func parseActionOriginWishPage(data string, prefix string) (action string, origin string, wishID uint, page int, ok bool) {
	rest := strings.TrimPrefix(data, prefix)
	parts := strings.Split(rest, ":")
	if len(parts) < 3 {
		return "", "", 0, 0, false
	}
	id64, err := strconv.ParseUint(parts[2], 10, 64)
	if err != nil || id64 == 0 {
		return "", "", 0, 0, false
	}
	if len(parts) > 3 {
		page, _ = strconv.Atoi(parts[3])
	}
	return parts[0], parts[1], uint(id64), page, true
}

func parseAndValidateLinks(raw string) ([]string, string) {
	fields := strings.Fields(raw)
	for _, link := range fields {
		if err := wish.ValidateLink(link); err != nil {
			return nil, link
		}
	}
	return fields, ""
}
