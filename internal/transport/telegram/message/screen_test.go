package message

import (
	"context"
	"encoding/json"
	"fmt"
	"giftBot/internal/domain/profile"
	"giftBot/internal/transport/telegram/keyboard"
	"giftBot/internal/transport/telegram/tgctx"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

type recorder struct {
	calls     []*http.Request
	editError string
	nextID    int
}

func (r *recorder) Do(req *http.Request) (*http.Response, error) {
	if err := req.ParseMultipartForm(1 << 20); err != nil {
		return nil, err
	}
	r.calls = append(r.calls, req)
	method := path.Base(req.URL.Path)
	result := `{"ok":true,"result":true}`
	switch method {
	case "sendMessage":
		r.nextID++
		result = fmt.Sprintf(`{"ok":true,"result":{"message_id":%d}}`, r.nextID)
	case "editMessageText":
		if r.editError != "" {
			result = fmt.Sprintf(`{"ok":false,"error_code":400,"description":%q}`, r.editError)
		} else {
			result = fmt.Sprintf(`{"ok":true,"result":{"message_id":%s}}`, req.FormValue("message_id"))
		}
	case "sendPhoto":
		r.nextID++
		result = fmt.Sprintf(`{"ok":true,"result":{"message_id":%d}}`, r.nextID)
	case "sendMediaGroup":
		r.nextID += 2
		result = fmt.Sprintf(`{"ok":true,"result":[{"message_id":%d},{"message_id":%d}]}`, r.nextID-1, r.nextID)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
}
func screenTest(t *testing.T) (*Store, *bot.Bot, *recorder, context.Context) {
	t.Helper()
	r := &recorder{nextID: 10}
	b, err := bot.New("test", bot.WithSkipGetMe(), bot.WithHTTPClient(0, r))
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore("https://gifts.example.com", zap.NewNop())
	ctx := tgctx.WithProfile(context.WithValue(context.Background(), contextKey{}, s), &profile.Model{TelegramID: 42})
	return s, b, r, ctx
}
func count(r *recorder, method string) int {
	n := 0
	for _, req := range r.calls {
		if path.Base(req.URL.Path) == method {
			n++
		}
	}
	return n
}
func TestNewScreenIncludesInlineKeyboardImmediately(t *testing.T) {
	_, b, r, ctx := screenTest(t)
	if _, err := Show(ctx, b, &bot.SendMessageParams{ChatID: int64(42), Text: "Меню", ReplyMarkup: keyboard.MainMenu()}); err != nil {
		t.Fatal(err)
	}
	if count(r, "sendMessage") != 1 || count(r, "editMessageReplyMarkup") != 0 {
		t.Fatal("new screen must include its keyboard without a second edit")
	}
	var markup models.InlineKeyboardMarkup
	if err := json.Unmarshal([]byte(r.calls[0].FormValue("reply_markup")), &markup); err != nil {
		t.Fatal(err)
	}
	if len(markup.InlineKeyboard) == 0 {
		t.Fatal("new screen has no inline keyboard")
	}
	if strings.Contains(r.calls[0].FormValue("reply_markup"), "remove_keyboard") {
		t.Fatal("ReplyKeyboardRemove makes the screen uneditable")
	}
}

func TestScreenEditsOneMessageAndSeparatesChats(t *testing.T) {
	_, b, r, ctx := screenTest(t)
	for _, text := range []string{"Меню", "Название", "Описание", "Фото", "Готово"} {
		if _, err := Show(ctx, b, &bot.SendMessageParams{ChatID: int64(42), Text: text, ReplyMarkup: keyboard.MainMenu()}); err != nil {
			t.Fatal(err)
		}
	}
	if count(r, "sendMessage") != 1 || count(r, "editMessageText") != 4 {
		t.Fatalf("send=%d edit=%d", count(r, "sendMessage"), count(r, "editMessageText"))
	}
	for _, req := range r.calls {
		if path.Base(req.URL.Path) == "editMessageText" && req.FormValue("message_id") != "11" {
			t.Fatal("screen ID changed")
		}
	}
	var markup models.InlineKeyboardMarkup
	if err := json.Unmarshal([]byte(r.calls[len(r.calls)-1].FormValue("reply_markup")), &markup); err != nil {
		t.Fatal(err)
	}
	hasWebApp, hasHome := false, false
	for _, row := range markup.InlineKeyboard {
		for _, btn := range row {
			hasWebApp = hasWebApp || btn.WebApp != nil
			hasHome = hasHome || btn.CallbackData == keyboard.CbMenu
		}
	}
	if !hasWebApp || !hasHome {
		t.Fatal("missing app or home navigation")
	}
	if _, err := Show(ctx, b, &bot.SendMessageParams{ChatID: int64(43), Text: "Другой чат"}); err != nil {
		t.Fatal(err)
	}
	if count(r, "sendMessage") != 2 {
		t.Fatal("chat screen was shared")
	}
}
func TestScreenEditErrors(t *testing.T) {
	for _, tc := range []struct {
		description string
		wantSend    int
		wantError   bool
	}{
		{"message is not modified", 1, false},
		{"message to edit not found", 2, false},
		{"message can't be edited", 2, false},
		{"message is too long", 1, true},
	} {
		t.Run(tc.description, func(t *testing.T) {
			_, b, r, ctx := screenTest(t)
			if _, err := Show(ctx, b, &bot.SendMessageParams{ChatID: int64(42), Text: "one"}); err != nil {
				t.Fatal(err)
			}
			r.editError = tc.description
			_, err := Edit(ctx, b, &bot.EditMessageTextParams{ChatID: int64(42), MessageID: 999, Text: "two"})
			if (err != nil) != tc.wantError || count(r, "sendMessage") != tc.wantSend {
				t.Fatalf("err=%v send=%d", err, count(r, "sendMessage"))
			}
		})
	}
}
func TestCallbackRestoresScreenAfterRestart(t *testing.T) {
	s, b, r, ctx := screenTest(t)
	cb := &models.Update{CallbackQuery: &models.CallbackQuery{Message: models.MaybeInaccessibleMessage{Message: &models.Message{ID: 77, Text: "menu", Chat: models.Chat{ID: 42}}}}}
	s.Middleware(func(ctx context.Context, b *bot.Bot, u *models.Update) {
		if _, err := Show(ctx, b, &bot.SendMessageParams{ChatID: int64(42), Text: "restored"}); err != nil {
			t.Fatal(err)
		}
	})(ctx, b, cb)
	if count(r, "sendMessage") != 0 || r.calls[0].FormValue("message_id") != "77" {
		t.Fatal("callback did not restore screen")
	}
}
func TestGalleryIsRemovedOnNavigation(t *testing.T) {
	_, b, r, ctx := screenTest(t)
	if _, err := Show(ctx, b, &bot.SendMessageParams{ChatID: int64(42), Text: "card"}); err != nil {
		t.Fatal(err)
	}
	if err := ShowPhotos(ctx, b, 42, []string{"one", "two"}, "gift"); err != nil {
		t.Fatal(err)
	}
	if err := ShowPhotos(ctx, b, 42, []string{"three"}, "gift"); err != nil {
		t.Fatal(err)
	}
	if count(r, "deleteMessage") != 2 {
		t.Fatal("previous album was not removed")
	}
	if _, err := Show(ctx, b, &bot.SendMessageParams{ChatID: int64(42), Text: "menu"}); err != nil {
		t.Fatal(err)
	}
	if count(r, "deleteMessage") != 3 || count(r, "sendMessage") != 1 {
		t.Fatal("gallery or screen duplicated")
	}
}
