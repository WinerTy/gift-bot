package message

import (
	"context"
	"errors"
	"giftBot/internal/transport/telegram/keyboard"
	"giftBot/internal/transport/telegram/tgctx"
	"strings"
	"sync"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

type contextKey struct{}
type screen struct {
	sync.Mutex
	id     int
	photos []int
}

// shortcut: screen IDs are in memory; callbacks restore them after restart. Persist them if command-only restart continuity is needed.
// Store keeps one editable text screen per chat, independently of wizard state.
type Store struct {
	mu         sync.Mutex
	chats      map[int64]*screen
	miniAppURL string
	logger     *zap.Logger
}

func NewStore(miniAppURL string, logger *zap.Logger) *Store {
	return &Store{chats: make(map[int64]*screen), miniAppURL: miniAppURL, logger: logger}
}

func (s *Store) chat(id int64) *screen {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chats[id] == nil {
		s.chats[id] = &screen{}
	}
	return s.chats[id]
}

func (s *Store) Middleware(next bot.HandlerFunc) bot.HandlerFunc {
	return func(ctx context.Context, b *bot.Bot, u *models.Update) {
		if cb := u.CallbackQuery; cb != nil && cb.Message.Message != nil {
			m := cb.Message.Message
			c := s.chat(m.Chat.ID)
			c.Lock()
			// A button in the existing screen restores its ID after a process restart.
			if c.id == 0 && m.Text != "" {
				c.id = m.ID
			}
			c.Unlock()
		}
		next(context.WithValue(ctx, contextKey{}, s), b, u)
	}
}

func Show(ctx context.Context, b *bot.Bot, p *bot.SendMessageParams) (*models.Message, error) {
	s, ok := ctx.Value(contextKey{}).(*Store)
	if !ok {
		return b.SendMessage(ctx, p)
	}
	id, ok := p.ChatID.(int64)
	if !ok {
		return nil, errors.New("screen requires int64 chat ID")
	}
	c := s.chat(id)
	c.Lock()
	defer c.Unlock()
	markup := s.markup(ctx, p.ReplyMarkup, id)
	if c.id != 0 {
		m, err := b.EditMessageText(ctx, &bot.EditMessageTextParams{
			ChatID: id, MessageID: c.id, Text: p.Text, ParseMode: p.ParseMode,
			Entities: p.Entities, LinkPreviewOptions: p.LinkPreviewOptions, ReplyMarkup: markup,
		})
		if err == nil || notModified(err) {
			s.clearPhotos(ctx, b, id, c)
			if m == nil {
				m = &models.Message{ID: c.id, Chat: models.Chat{ID: id}}
			}
			return m, nil
		}
		// Do not duplicate messages on rate limits, network failures or invalid text.
		if !missingMessage(err) {
			return nil, err
		}
	}
	params := *p
	// ReplyKeyboardRemove would make this message uneditable; attach inline buttons immediately.
	params.ReplyMarkup = markup
	m, err := b.SendMessage(ctx, &params)
	if err != nil {
		return nil, err
	}
	c.id = m.ID
	s.clearPhotos(ctx, b, id, c)
	return m, nil
}

func Edit(ctx context.Context, b *bot.Bot, p *bot.EditMessageTextParams) (*models.Message, error) {
	if _, ok := ctx.Value(contextKey{}).(*Store); !ok {
		m, err := b.EditMessageText(ctx, p)
		if notModified(err) {
			return m, nil
		}
		return m, err
	}
	return Show(ctx, b, &bot.SendMessageParams{ChatID: p.ChatID, Text: p.Text, ParseMode: p.ParseMode, Entities: p.Entities, LinkPreviewOptions: p.LinkPreviewOptions, ReplyMarkup: p.ReplyMarkup})
}

func (s *Store) markup(ctx context.Context, markup models.ReplyMarkup, chatID int64) models.ReplyMarkup {
	in, _ := markup.(*models.InlineKeyboardMarkup)
	out := &models.InlineKeyboardMarkup{}
	if in != nil {
		out.InlineKeyboard = append(out.InlineKeyboard, in.InlineKeyboard...)
	}
	_, registered := tgctx.Profile(ctx)
	if registered {
		menu := false
		for _, row := range out.InlineKeyboard {
			for _, btn := range row {
				if btn.CallbackData == keyboard.CbMenu {
					menu = true
				}
			}
		}
		if !menu {
			out.InlineKeyboard = append(out.InlineKeyboard, []models.InlineKeyboardButton{{Text: "⌂ Главное меню", CallbackData: keyboard.CbMenu}})
		}
	}
	if s.miniAppURL != "" && chatID > 0 && in != nil {
		for _, row := range in.InlineKeyboard {
			for _, btn := range row {
				if btn.CallbackData == keyboard.CbMenuProfile {
					out.InlineKeyboard = append(out.InlineKeyboard, []models.InlineKeyboardButton{{Text: "Открыть приложение", WebApp: &models.WebAppInfo{URL: s.miniAppURL}}})
				}
			}
		}
	}
	if len(out.InlineKeyboard) == 0 {
		return nil
	}
	return out
}

func notModified(err error) bool {
	return err != nil && errors.Is(err, bot.ErrorBadRequest) && strings.Contains(err.Error(), "message is not modified")
}
func missingMessage(err error) bool {
	return err != nil && errors.Is(err, bot.ErrorBadRequest) && (strings.Contains(err.Error(), "message to edit not found") || strings.Contains(err.Error(), "message can't be edited"))
}

// Photos cannot be turned into a text screen; remove the previous gallery on navigation.
func ShowPhotos(ctx context.Context, b *bot.Bot, chatID int64, photos []string, title string) error {
	s, _ := ctx.Value(contextKey{}).(*Store)
	var c *screen
	if s != nil {
		c = s.chat(chatID)
		c.Lock()
		defer c.Unlock()
	}
	var messages []*models.Message
	if len(photos) == 1 {
		m, err := b.SendPhoto(ctx, &bot.SendPhotoParams{ChatID: chatID, Photo: &models.InputFileString{Data: photos[0]}, Caption: title})
		if err != nil {
			return err
		}
		messages = append(messages, m)
	} else {
		media := make([]models.InputMedia, 0, len(photos))
		for i, id := range photos {
			p := &models.InputMediaPhoto{Media: id}
			if i == 0 {
				p.Caption = title
			}
			media = append(media, p)
		}
		result, err := b.SendMediaGroup(ctx, &bot.SendMediaGroupParams{ChatID: chatID, Media: media})
		if err != nil {
			return err
		}
		messages = append(messages, result...)
	}
	if s != nil {
		s.clearPhotos(ctx, b, chatID, c)
		for _, m := range messages {
			if m != nil {
				c.photos = append(c.photos, m.ID)
			}
		}
	}
	return nil
}

func (s *Store) clearPhotos(ctx context.Context, b *bot.Bot, chatID int64, c *screen) {
	var remaining []int
	for _, id := range c.photos {
		_, err := b.DeleteMessage(ctx, &bot.DeleteMessageParams{ChatID: chatID, MessageID: id})
		if err != nil && !strings.Contains(err.Error(), "message to delete not found") {
			remaining = append(remaining, id)
			s.logger.Warn("failed to remove gallery message", zap.Int64("chat_id", chatID), zap.Int("message_id", id), zap.Error(err))
		}
	}
	c.photos = remaining
}
