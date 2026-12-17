package telegram

import (
	"context"
	"giftBot/internal/config"
	"giftBot/internal/domain/profile"
	"giftBot/internal/domain/saving"
	"giftBot/internal/domain/wish"
	"giftBot/internal/transport/telegram/handler"
	"giftBot/internal/transport/telegram/keyboard"
	"giftBot/internal/transport/telegram/message"
	"giftBot/internal/transport/telegram/middleware"
	"giftBot/internal/transport/telegram/state"
	"giftBot/internal/transport/telegram/tgctx"
	"github.com/go-telegram/bot/models"

	"github.com/go-telegram/bot"
	"go.uber.org/zap"
)

type Bot struct {
	client *bot.Bot
	states *state.Store
	logger *zap.Logger
}

func New(
	cfg config.Telegram,
	profileSrv *profile.Service,
	wishSrv *wish.Service,
	savingSrv *saving.Service,
	logger *zap.Logger,
	miniAppURL string,
) (*Bot, error) {
	states := state.NewStore()

	profileH := handler.NewProfileHandler(profileSrv, logger)
	wishH := handler.NewWishHandler(wishSrv, savingSrv, profileSrv, states, logger)
	savingH := handler.NewSavingHandler(savingSrv, wishSrv, profileSrv, states, logger)
	defaultH := handler.NewDefaultHandler(states, logger)

	wishH.RegisterSteps(defaultH)
	savingH.RegisterSteps(defaultH)

	opts := []bot.Option{
		// Фото альбома приходят отдельными апдейтами; обрабатываем их по порядку.
		bot.WithNotAsyncHandlers(),
		bot.WithErrorsHandler(func(err error) {
			logger.Error("telegram bot polling error", zap.Error(err))
		}),
		bot.WithMiddlewares(
			middleware.RecoverAndLog(logger),
			message.NewStore(miniAppURL, logger).Middleware,
			middleware.AuthAndLoadProfile(profileSrv, logger),
		),
		bot.WithDefaultHandler(defaultH.Handle),
	}

	client, err := bot.New(cfg.Token, opts...)
	if err != nil {
		return nil, err
	}

	requireProfile := middleware.RequireProfile()
	clearState := middleware.ClearState(states)

	// Регистрация и профиль
	client.RegisterHandler(bot.HandlerTypeMessageText, "/start", bot.MatchTypeExact, profileH.Start, clearState)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, handler.PrefixProfileGender, bot.MatchTypePrefix, profileH.OnSelectGender)
	client.RegisterHandler(bot.HandlerTypeMessageText, "/profile", bot.MatchTypeExact, profileH.ShowProfile, clearState, requireProfile)
	client.RegisterHandler(bot.HandlerTypeMessageText, keyboard.BtnMyProfile, bot.MatchTypeExact, profileH.ShowProfile, clearState, requireProfile)

	// Добавление желания
	client.RegisterHandler(bot.HandlerTypeMessageText, "/cancel", bot.MatchTypeExact, wishH.CancelCreate)
	client.RegisterHandler(bot.HandlerTypeMessageText, "/add_wish", bot.MatchTypeExact, wishH.StartCreate, clearState, requireProfile)
	client.RegisterHandler(bot.HandlerTypeMessageText, keyboard.BtnAddWish, bot.MatchTypeExact, wishH.StartCreate, clearState, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.CbWishAdd, bot.MatchTypeExact, wishH.StartCreate, clearState, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.CbWishCancel, bot.MatchTypeExact, wishH.CancelCreate)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.CbWishSkipDesc, bot.MatchTypeExact, wishH.OnSkipDescription, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.CbWishSkipPrice, bot.MatchTypeExact, wishH.OnSkipPrice, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.CbWishSkipLinks, bot.MatchTypeExact, wishH.OnSkipLinks, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.CbWishSkipPhoto, bot.MatchTypeExact, wishH.OnSkipPhoto, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.CbWishFinishDetails, bot.MatchTypeExact, wishH.OnFinishDetails, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixWishPhoto, bot.MatchTypePrefix, wishH.OnViewPhoto, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixWishCreateType, bot.MatchTypePrefix, wishH.OnSelectType, requireProfile)

	// Списки и карточки желаний (свои, партнёра, общие)
	client.RegisterHandler(bot.HandlerTypeMessageText, "/wishes", bot.MatchTypeExact, wishH.ShowMyWishes, clearState, requireProfile)
	client.RegisterHandler(bot.HandlerTypeMessageText, keyboard.BtnMyWishes, bot.MatchTypeExact, wishH.ShowMyWishes, clearState, requireProfile)
	client.RegisterHandler(bot.HandlerTypeMessageText, "/partner_wishes", bot.MatchTypeExact, wishH.ShowPartnerWishes, clearState, requireProfile)
	client.RegisterHandler(bot.HandlerTypeMessageText, keyboard.BtnPartnerWishes, bot.MatchTypeExact, wishH.ShowPartnerWishes, clearState, requireProfile)
	client.RegisterHandler(bot.HandlerTypeMessageText, "/shared_wishes", bot.MatchTypeExact, wishH.ShowSharedWishes, clearState, requireProfile)
	client.RegisterHandler(bot.HandlerTypeMessageText, keyboard.BtnSharedWishes, bot.MatchTypeExact, wishH.ShowSharedWishes, clearState, requireProfile)

	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixWishPage, bot.MatchTypePrefix, wishH.OnWishPage, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixWishView, bot.MatchTypePrefix, wishH.OnViewWish, requireProfile)

	// Приоритет, бронирование, редактирование и удаление желаний
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixWishPriority, bot.MatchTypePrefix, wishH.OnTogglePriority, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixWishReserve, bot.MatchTypePrefix, wishH.OnToggleReserve, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixWishEditMenu, bot.MatchTypePrefix, wishH.OnEditMenu, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixWishEditField, bot.MatchTypePrefix, wishH.OnEditField, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixWishEditClear, bot.MatchTypePrefix, wishH.OnEditClear, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixWishEditType, bot.MatchTypePrefix, wishH.OnEditType, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixWishDeleteAsk, bot.MatchTypePrefix, wishH.OnDeleteAsk, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixWishDeleteOk, bot.MatchTypePrefix, wishH.OnDeleteConfirm, requireProfile)

	// Накопления / копилки (личные и общие)
	client.RegisterHandler(bot.HandlerTypeMessageText, "/savings", bot.MatchTypeExact, savingH.ShowSavings, clearState, requireProfile)
	client.RegisterHandler(bot.HandlerTypeMessageText, keyboard.BtnSavings, bot.MatchTypeExact, savingH.ShowSavings, clearState, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixSavingList, bot.MatchTypePrefix, savingH.OnSavingsPage, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixSavingStart, bot.MatchTypePrefix, savingH.OnStartSaving, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixSavingView, bot.MatchTypePrefix, savingH.OnViewSaving, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixSavingQuickAdd, bot.MatchTypePrefix, savingH.OnQuickAdd, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixSavingInput, bot.MatchTypePrefix, savingH.OnPromptInput, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixSavingComplete, bot.MatchTypePrefix, savingH.OnComplete, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixSavingCancelAsk, bot.MatchTypePrefix, savingH.OnCancelAsk, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.PrefixSavingCancelOk, bot.MatchTypePrefix, savingH.OnCancelConfirm, requireProfile)
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.CbSavingAbortInput, bot.MatchTypeExact, savingH.OnAbortInput, requireProfile)

	// Adapt inline navigation to the existing command handlers.
	menuHandler := func(fn bot.HandlerFunc) bot.HandlerFunc {
		return func(ctx context.Context, b *bot.Bot, u *models.Update) {
			cb := u.CallbackQuery
			if cb == nil {
				return
			}
			_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{CallbackQueryID: cb.ID})
			_, chatID, ok := tgctx.ExtractUser(u)
			if !ok {
				return
			}
			command := *u
			command.CallbackQuery = nil
			command.Message = &models.Message{From: &cb.From, Chat: models.Chat{ID: chatID}}
			fn(ctx, b, &command)
		}
	}
	for data, fn := range map[string]bot.HandlerFunc{
		keyboard.CbMenu: profileH.Start, keyboard.CbMenuProfile: profileH.ShowProfile,
		keyboard.CbMenuMy: wishH.ShowMyWishes, keyboard.CbMenuPartner: wishH.ShowPartnerWishes,
		keyboard.CbMenuShared: wishH.ShowSharedWishes, keyboard.CbMenuSavings: savingH.ShowSavings,
	} {
		client.RegisterHandler(bot.HandlerTypeCallbackQueryData, data, bot.MatchTypeExact, menuHandler(fn), clearState, requireProfile)
	}

	// Служебные callback
	client.RegisterHandler(bot.HandlerTypeCallbackQueryData, keyboard.CbNoop, bot.MatchTypeExact, wishH.OnNoop)

	return &Bot{
		client: client,
		states: states,
		logger: logger,
	}, nil
}

func (b *Bot) Client() *bot.Bot { return b.client }

func (b *Bot) Start(ctx context.Context) {
	b.logger.Info("starting telegram bot")
	b.client.Start(ctx)
	b.logger.Info("telegram bot stopped")
}
