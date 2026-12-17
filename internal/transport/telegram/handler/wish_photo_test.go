package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"giftBot/internal/domain/profile"
	"giftBot/internal/domain/wish"
	"giftBot/internal/persistence/sqlite"
	"giftBot/internal/transport/telegram/keyboard"
	"giftBot/internal/transport/telegram/state"
	"giftBot/internal/transport/telegram/tgctx"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"testing"

	glebarez "github.com/glebarez/sqlite"
	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type telegramRecorder struct {
	requests  []*http.Request
	failPhoto bool
}

func (r *telegramRecorder) Do(req *http.Request) (*http.Response, error) {
	if err := req.ParseMultipartForm(1 << 20); err != nil {
		return nil, err
	}
	r.requests = append(r.requests, req)
	method := path.Base(req.URL.Path)
	result := `{"ok":true,"result":{"message_id":10,"chat":{"id":42,"type":"private"}}}`
	if method == "answerCallbackQuery" {
		result = `{"ok":true,"result":true}`
	}
	if method == "sendMediaGroup" {
		result = `{"ok":true,"result":[{"message_id":10},{"message_id":11}]}`
	}
	if r.failPhoto && (method == "sendPhoto" || method == "sendMediaGroup") {
		result = `{"ok":false,"error_code":400,"description":"invalid photo"}`
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(result))}, nil
}

func newPhotoTestHandler(t *testing.T) (*WishHandler, *bot.Bot, context.Context, *telegramRecorder) {
	t.Helper()
	db, err := gorm.Open(glebarez.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&wish.Model{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	logger := zap.NewNop()
	srv := wish.NewService(sqlite.NewWishRepository(db, logger), logger)
	h := NewWishHandler(srv, nil, nil, state.NewStore(), logger)
	recorder := &telegramRecorder{}
	b, err := bot.New("test-token", bot.WithSkipGetMe(), bot.WithHTTPClient(0, recorder))
	if err != nil {
		t.Fatal(err)
	}
	ctx := tgctx.WithProfile(context.Background(), &profile.Model{Model: gorm.Model{ID: 1}, TelegramID: 42})
	return h, b, ctx, recorder
}

func photoTestMessage(text string) *models.Update {
	return &models.Update{Message: &models.Message{
		From: &models.User{ID: 42}, Chat: models.Chat{ID: 42}, Text: text,
	}}
}

func photoTestUpload(fileID, groupID string) *models.Update {
	update := photoTestMessage("")
	update.Message.Photo = []models.PhotoSize{{FileID: fileID, Width: 800, Height: 600}}
	update.Message.MediaGroupID = groupID
	return update
}

func photoTestCallback(data string) *models.Update {
	return &models.Update{CallbackQuery: &models.CallbackQuery{
		ID: "callback", From: models.User{ID: 42}, Data: data,
		Message: models.MaybeInaccessibleMessage{Message: &models.Message{ID: 10, Chat: models.Chat{ID: 42}, Text: "Шаг"}},
	}}
}

func TestPhotoFileID(t *testing.T) {
	for _, tc := range []struct {
		name    string
		message models.Message
		want    string
	}{
		{"text is not a photo", models.Message{Text: "file-id"}, ""},
		{"empty photo", models.Message{Photo: []models.PhotoSize{{}}}, ""},
		{"largest size regardless of order", models.Message{Photo: []models.PhotoSize{
			{FileID: "large", Width: 1000, Height: 1000},
			{FileID: "small", Width: 100, Height: 100},
			{Width: 2000, Height: 2000},
		}}, "large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := photoFileID(&tc.message); got != tc.want {
				t.Fatalf("file ID = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWishCreateWithPhotosThroughDefaultHandler(t *testing.T) {
	h, b, ctx, _ := newPhotoTestHandler(t)
	def := NewDefaultHandler(h.states, zap.NewNop())
	h.RegisterSteps(def)
	h.StartCreate(ctx, b, photoTestMessage(""))
	def.Handle(ctx, b, photoTestMessage("Наушники"))
	h.OnSkipDescription(ctx, b, photoTestCallback(keyboard.CbWishSkipDesc))
	h.OnSkipPrice(ctx, b, photoTestCallback(keyboard.CbWishSkipPrice))
	def.Handle(ctx, b, photoTestMessage("https://example.com/gift"))
	def.Handle(ctx, b, photoTestMessage("not a photo"))
	for _, upload := range []struct{ fileID, group string }{
		{"single", ""}, {"album-1", "album"}, {"album-2", "album"}, {"album-2", "album"},
	} {
		def.Handle(ctx, b, photoTestUpload(upload.fileID, upload.group))
		entry, ok := h.states.Get(42)
		if !ok || entry.Step != StepWishPhoto {
			t.Fatalf("photo input must stay active until Done: %+v", entry)
		}
	}
	h.OnSkipPhoto(ctx, b, photoTestCallback(keyboard.CbWishSkipPhoto))
	h.OnSelectType(ctx, b, photoTestCallback(keyboard.PrefixWishCreateType+string(wish.Public)))
	items, err := h.srv.ListMyWishes(ctx, 1)
	if err != nil || len(items) != 1 || !slices.Equal(items[0].Photos(), []string{"single", "album-1", "album-2"}) || len(items[0].ExternalLinks) != 1 {
		t.Fatalf("photo draft was not saved: items=%+v err=%v", items, err)
	}
	if _, ok := h.states.Get(42); ok {
		t.Fatal("draft was not cleared after saving")
	}
}

func TestWishPhotoCanBeSkipped(t *testing.T) {
	h, b, ctx, _ := newPhotoTestHandler(t)
	h.states.Set(42, StepWishLinks, &wishDraft{Title: "Книга"})
	h.OnSkipLinks(ctx, b, photoTestCallback(keyboard.CbWishSkipLinks))
	entry, _ := h.states.Get(42)
	if entry.Step != StepWishPhoto {
		t.Fatal("skipped links did not lead to photo step")
	}
	h.OnSkipPhoto(ctx, b, photoTestCallback(keyboard.CbWishSkipPhoto))
	h.OnSelectType(ctx, b, photoTestCallback(keyboard.PrefixWishCreateType+string(wish.Private)))
	items, err := h.srv.ListMyWishes(ctx, 1)
	if err != nil || len(items) != 1 || len(items[0].Photos()) != 0 {
		t.Fatalf("cannot save without photos: items=%+v err=%v", items, err)
	}
}

func TestFinishDetailsPreservesDraftAndRejectsStaleButtons(t *testing.T) {
	h, b, ctx, _ := newPhotoTestHandler(t)
	for _, step := range []state.Step{StepWishDescription, StepWishPrice, StepWishLinks, StepWishPhoto, StepWishTitle, StepWishType} {
		draft := &wishDraft{Title: "Книга", Description: "В твёрдой обложке", PhotoFileIDs: []string{"photo", "second"}}
		h.states.Set(42, step, draft)
		h.OnFinishDetails(ctx, b, photoTestCallback(keyboard.CbWishFinishDetails))
		entry, _ := h.states.Get(42)
		want := StepWishType
		if step == StepWishTitle {
			want = StepWishTitle
		}
		if entry.Step != want || entry.Data != draft || len(draft.PhotoFileIDs) != 2 {
			t.Fatalf("step %s: unexpected draft transition: %+v", step, entry)
		}
	}
}

func TestPhotoAtTextStepDoesNotEraseDescription(t *testing.T) {
	h, b, ctx, _ := newPhotoTestHandler(t)
	def := NewDefaultHandler(h.states, zap.NewNop())
	h.RegisterSteps(def)
	draft := &wishDraft{Title: "Книга", Description: "Сохранить это"}
	h.states.Set(42, StepWishDescription, draft)
	def.Handle(ctx, b, photoTestUpload("photo", ""))
	entry, _ := h.states.Get(42)
	if entry.Step != StepWishDescription || draft.Description != "Сохранить это" {
		t.Fatal("photo consumed a text step or erased the draft")
	}
}

func TestPhotoDraftLimitPreservesCollectedPhotos(t *testing.T) {
	h, b, ctx, _ := newPhotoTestHandler(t)
	draft := &wishDraft{Title: "Книга"}
	h.states.Set(42, StepWishPhoto, draft)
	for i := range wish.MaxPhotos + 1 {
		entry, _ := h.states.Get(42)
		h.onPhotoInput(ctx, b, photoTestUpload(fmt.Sprintf("photo-%d", i), "album"), entry)
	}
	if len(draft.PhotoFileIDs) != wish.MaxPhotos || draft.PhotoFileIDs[0] != "photo-0" || draft.PhotoFileIDs[wish.MaxPhotos-1] != "photo-9" {
		t.Fatalf("limit damaged draft photos: %v", draft.PhotoFileIDs)
	}
	h.OnSkipPhoto(ctx, b, photoTestCallback(keyboard.CbWishSkipPhoto))
	h.OnSelectType(ctx, b, photoTestCallback(keyboard.PrefixWishCreateType+string(wish.Public)))
	items, err := h.srv.ListMyWishes(ctx, 1)
	if err != nil || len(items) != 1 || len(items[0].Photos()) != wish.MaxPhotos {
		t.Fatalf("cannot save full album: items=%+v err=%v", items, err)
	}
}

func TestEditAndRemoveWishPhotos(t *testing.T) {
	h, b, ctx, _ := newPhotoTestHandler(t)
	item, err := h.srv.CreateWish(ctx, wish.CreateWishParams{CreatedBy: 1, Title: "Книга", PhotoFileIDs: []string{"old"}})
	if err != nil {
		t.Fatal(err)
	}
	suffix := "my:1:0"
	h.OnEditField(ctx, b, photoTestCallback(keyboard.PrefixWishEditField+"photo:"+suffix))
	entry, _ := h.states.Get(42)
	if entry.Step != StepWishEditPhoto {
		t.Fatal("edit menu did not start photo input")
	}
	h.onEditPhotoInput(ctx, b, photoTestMessage("not a photo"), entry)
	for _, fileID := range []string{"new-1", "new-2"} {
		h.onEditPhotoInput(ctx, b, photoTestUpload(fileID, "album"), entry)
		if current, ok := h.states.Get(42); !ok || current.Step != StepWishEditPhoto {
			t.Fatal("editing ended before all album photos arrived")
		}
	}
	loaded, err := h.srv.GetForViewer(ctx, item.ID, 1)
	if err != nil || !slices.Equal(loaded.Photos(), []string{"old", "new-1", "new-2"}) {
		t.Fatalf("append lost saved photos: item=%+v err=%v", loaded, err)
	}
	h.OnViewWish(ctx, b, photoTestCallback(keyboard.PrefixWishView+suffix))
	if _, ok := h.states.Get(42); ok {
		t.Fatal("Done did not finish photo editing")
	}
	h.OnEditClear(ctx, b, photoTestCallback(keyboard.PrefixWishEditClear+"photo:"+suffix))
	loaded, err = h.srv.GetForViewer(ctx, item.ID, 1)
	if err != nil || len(loaded.Photos()) != 0 {
		t.Fatalf("photos not removed: item=%+v err=%v", loaded, err)
	}
}

func TestViewPhotosChecksAccessAndHandlesTelegramFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		wishType   wish.Type
		creator    uint
		photos     []string
		fail       bool
		wantMethod string
	}{
		{"own private photo", wish.Private, 1, []string{"photo"}, false, "sendPhoto"},
		{"partner public album", wish.Public, 2, []string{"first", "second", "third"}, false, "sendMediaGroup"},
		{"partner private album denied", wish.Private, 2, []string{"secret", "secret-2"}, false, ""},
		{"no photo", wish.Public, 1, nil, false, ""},
		{"Telegram rejects photo", wish.Public, 1, []string{"photo"}, true, "sendPhoto"},
		{"Telegram rejects album", wish.Public, 1, []string{"photo", "second"}, true, "sendMediaGroup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, b, ctx, recorder := newPhotoTestHandler(t)
			_, err := h.srv.CreateWish(ctx, wish.CreateWishParams{
				CreatedBy: tc.creator, Title: "Книга", Type: tc.wishType, PhotoFileIDs: tc.photos,
			})
			if err != nil {
				t.Fatal(err)
			}
			recorder.failPhoto = tc.fail
			h.OnViewPhoto(ctx, b, photoTestCallback(keyboard.PrefixWishPhoto+"my:1:0"))
			var gotMethod string
			for _, req := range recorder.requests {
				method := path.Base(req.URL.Path)
				if method == "sendPhoto" {
					gotMethod = method
					if req.FormValue("photo") != tc.photos[0] || req.FormValue("caption") != "Книга" {
						t.Fatalf("unexpected photo request: %v", req.Form)
					}
				}
				if method == "sendMediaGroup" {
					gotMethod = method
					var media []struct{ Type, Media, Caption string }
					if err := json.Unmarshal([]byte(req.FormValue("media")), &media); err != nil || len(media) != len(tc.photos) {
						t.Fatalf("invalid media group: %s err=%v", req.FormValue("media"), err)
					}
					for i, photo := range media {
						if photo.Type != "photo" || photo.Media != tc.photos[i] || (i == 0 && photo.Caption != "Книга") || (i > 0 && photo.Caption != "") {
							t.Fatalf("unexpected album item: %+v", photo)
						}
					}
				}
			}
			if gotMethod != tc.wantMethod {
				t.Fatalf("media method = %q, want %q", gotMethod, tc.wantMethod)
			}
			if tc.fail && recorder.requests[len(recorder.requests)-1].FormValue("show_alert") != "true" {
				t.Fatal("Telegram failure was not shown to user")
			}
		})
	}
}

type failingPhotoAppend struct {
	WishService
	err error
}

func (f failingPhotoAppend) AddPhoto(context.Context, uint, uint, string) (*wish.Model, error) {
	return nil, f.err
}

func TestFailedPhotoAppendPreservesSavedPhotosAndSession(t *testing.T) {
	for _, failure := range []error{errors.New("database unavailable"), wish.ErrTooManyPhotos} {
		h, b, ctx, _ := newPhotoTestHandler(t)
		item, err := h.srv.CreateWish(ctx, wish.CreateWishParams{CreatedBy: 1, Title: "Книга", PhotoFileIDs: []string{"existing"}})
		if err != nil {
			t.Fatal(err)
		}
		srv := h.srv
		h.srv = failingPhotoAppend{WishService: srv, err: failure}
		h.states.Set(42, StepWishEditPhoto, wishEditContext{WishID: item.ID, Origin: keyboard.OriginMy})
		entry, _ := h.states.Get(42)
		h.onEditPhotoInput(ctx, b, photoTestUpload("new", ""), entry)
		if current, ok := h.states.Get(42); !ok || current.Step != StepWishEditPhoto {
			t.Fatal("failed upload ended photo editing")
		}
		loaded, err := srv.GetForViewer(ctx, item.ID, 1)
		if err != nil || !slices.Equal(loaded.Photos(), []string{"existing"}) {
			t.Fatalf("failed upload modified saved photos: item=%+v err=%v", loaded, err)
		}
	}
}

type failingWishCreate struct{ WishService }

func (f failingWishCreate) CreateWish(context.Context, wish.CreateWishParams) (*wish.Model, error) {
	return nil, errors.New("database unavailable")
}

func TestFailedCreateKeepsPhotoDraftForRetry(t *testing.T) {
	h, b, ctx, _ := newPhotoTestHandler(t)
	draft := &wishDraft{Title: "Книга", PhotoFileIDs: []string{"photo", "second"}}
	h.states.Set(42, StepWishType, draft)
	srv := h.srv
	h.srv = failingWishCreate{srv}
	cb := photoTestCallback(keyboard.PrefixWishCreateType + string(wish.Public))
	h.OnSelectType(ctx, b, cb)
	entry, ok := h.states.Get(42)
	if !ok || entry.Step != StepWishType || entry.Data != draft {
		t.Fatal("failed save discarded photo draft")
	}
	h.srv = srv
	h.OnSelectType(ctx, b, cb)
	items, err := srv.ListMyWishes(ctx, 1)
	if err != nil || len(items) != 1 || !slices.Equal(items[0].Photos(), draft.PhotoFileIDs) {
		t.Fatalf("retry did not save photos: items=%+v err=%v", items, err)
	}
}
