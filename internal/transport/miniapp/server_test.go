package miniapp

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"giftBot/internal/config"
	"giftBot/internal/domain/money"
	"giftBot/internal/domain/profile"
	"giftBot/internal/domain/saving"
	"giftBot/internal/domain/wish"
	"giftBot/internal/persistence/sqlite"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	glebarez "github.com/glebarez/sqlite"
	"github.com/go-telegram/bot"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const testToken = "123:test-secret"

func signedData(t *testing.T, id int64, at time.Time, token string) string {
	t.Helper()
	user, _ := json.Marshal(map[string]any{"id": id, "first_name": "Пользователь"})
	fields := url.Values{"auth_date": {strconv.FormatInt(at.Unix(), 10)}, "user": {string(user)}}
	keys := []string{"auth_date", "user"}
	sort.Strings(keys)
	var lines []string
	for _, k := range keys {
		lines = append(lines, k+"="+fields.Get(k))
	}
	secret := hmac.New(sha256.New, []byte("WebAppData"))
	secret.Write([]byte(token))
	signature := hmac.New(sha256.New, secret.Sum(nil))
	signature.Write([]byte(strings.Join(lines, "\n")))
	fields.Set("hash", hex.EncodeToString(signature.Sum(nil)))
	return fields.Encode()
}
func setup(t *testing.T) *Server {
	t.Helper()
	logger := zap.NewNop()
	db, err := gorm.Open(glebarez.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&profile.Model{}, &wish.Model{}, &saving.Model{}, &saving.Entry{}); err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	profiles := profile.NewService(sqlite.NewProfileRepository(db, logger), []int64{42, 43, 44}, logger)
	wishes := wish.NewService(sqlite.NewWishRepository(db, logger), logger)
	savings := saving.NewService(sqlite.NewSavingRepository(db, logger), wishes, logger)
	for _, id := range []int64{42, 43} {
		if _, err := profiles.CreateProfile(context.Background(), profile.CreateProfileParams{Name: fmt.Sprint(id), TelegramID: id}); err != nil {
			t.Fatal(err)
		}
	}
	b, err := bot.New(testToken, bot.WithSkipGetMe(), bot.WithHTTPClient(0, photoTransport{}))
	if err != nil {
		t.Fatal(err)
	}
	return New(config.Config{Telegram: config.Telegram{Token: testToken}, Http: config.Http{Port: 8080}, MiniApp: config.MiniApp{URL: "https://gifts.example.com"}}, profiles, wishes, savings, b, logger)
}
func call(t *testing.T, s *Server, id int64, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Authorization", "tma "+signedData(t, id, time.Now(), testToken))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(w, r)
	return w
}
func requireStatus(t *testing.T, r *httptest.ResponseRecorder, status int) {
	t.Helper()
	if r.Code != status {
		t.Fatalf("status=%d want=%d body=%s", r.Code, status, r.Body.String())
	}
}
func TestMiniAppAuthorization(t *testing.T) {
	s := setup(t)
	for _, tc := range []struct {
		name, auth string
		status     int
	}{
		{"missing", "", 401},
		{"invalid", "tma user=forged&hash=bad", 401},
		{"other bot", "tma " + signedData(t, 42, time.Now(), "other-token"), 401},
		{"expired", "tma " + signedData(t, 42, time.Now().Add(-2*time.Hour), testToken), 401},
		{"future", "tma " + signedData(t, 42, time.Now().Add(time.Hour), testToken), 401},
		{"denied", "tma " + signedData(t, 999, time.Now(), testToken), 403},
		{"valid", "tma " + signedData(t, 42, time.Now(), testToken), 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/api/me", nil)
			r.Header.Set("Authorization", tc.auth)
			w := httptest.NewRecorder()
			s.http.Handler.ServeHTTP(w, r)
			requireStatus(t, w, tc.status)
		})
	}
	r := httptest.NewRequest("POST", "/api/wishes", strings.NewReader(`{}`))
	r.Header.Set("Origin", "https://evil.example")
	r.Header.Set("Authorization", "tma "+signedData(t, 42, time.Now(), testToken))
	w := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(w, r)
	requireStatus(t, w, 403)
	requireStatus(t, call(t, s, 44, "GET", "/api/me", ""), 200)
	requireStatus(t, call(t, s, 44, "GET", "/api/wishes", ""), 403)
	requireStatus(t, call(t, s, 44, "POST", "/api/profile", `{"gender":"unknown"}`), 201)
	requireStatus(t, call(t, s, 44, "GET", "/api/wishes", ""), 200)
}
func TestMiniAppWishLifecycleAndPrivacy(t *testing.T) {
	s := setup(t)
	response := call(t, s, 42, "POST", "/api/wishes", `{"title":"Фотоаппарат","description":"Чёрный","type":"private","price":500000,"links":["https://example.com"]}`)
	requireStatus(t, response, 201)
	var created wishView
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	target := fmt.Sprintf("/api/wishes/%d", created.ID)
	requireStatus(t, call(t, s, 43, "GET", target, ""), 403)
	requireStatus(t, call(t, s, 43, "GET", target+"/photos/0", ""), 403)
	requireStatus(t, call(t, s, 42, "PUT", target, `{"title":"Changed","type":"private","links":["javascript:alert(1)"]}`), 400)
	loaded, err := s.wishes.GetForViewer(context.Background(), created.ID, 1)
	if err != nil || loaded.Title != "Фотоаппарат" {
		t.Fatalf("partial update persisted: %+v %v", loaded, err)
	}
	requireStatus(t, call(t, s, 42, "PUT", target, `{"title":"Фотоаппарат","type":"public","price":500000}`), 200)
	requireStatus(t, call(t, s, 43, "PUT", target, `{"title":"forged","type":"public"}`), 403)
	requireStatus(t, call(t, s, 43, "POST", target+"/reserve", ""), 200)
	owner := call(t, s, 42, "GET", target, "")
	requireStatus(t, owner, 200)
	if strings.Contains(owner.Body.String(), `"reserved":true`) || strings.Contains(owner.Body.String(), "reserved_by\"") || strings.Contains(owner.Body.String(), "PhotoFile") {
		t.Fatal("private reservation or internal model leaked")
	}
	partner := call(t, s, 43, "GET", target, "")
	requireStatus(t, partner, 200)
	if !strings.Contains(partner.Body.String(), `"reserved_by_me":true`) {
		t.Fatal("partner cannot see own reservation")
	}
	requireStatus(t, call(t, s, 43, "POST", target+"/unreserve", ""), 200)
	requireStatus(t, call(t, s, 42, "PUT", target, `{"title":"Общий","type":"shared"}`), 200)
	requireStatus(t, call(t, s, 43, "PUT", target, `{"title":"Вместе","type":"shared"}`), 200)
	requireStatus(t, call(t, s, 43, "PUT", target, `{"title":"Скрыть","type":"private"}`), 403)
	requireStatus(t, call(t, s, 43, "DELETE", target, ""), 403)
	requireStatus(t, call(t, s, 42, "DELETE", target, ""), 200)
	requireStatus(t, call(t, s, 42, "GET", target, ""), 404)
}
func TestMiniAppSavingsLifecycleAndPrivacy(t *testing.T) {
	s := setup(t)
	ctx := context.Background()
	price := money.Money(100000)
	item, err := s.wishes.CreateWish(ctx, wish.CreateWishParams{CreatedBy: 1, Title: "Подарок", Type: wish.Public, Price: &price})
	if err != nil {
		t.Fatal(err)
	}
	response := call(t, s, 43, "POST", "/api/savings", fmt.Sprintf(`{"wish_id":%d,"target":100000}`, item.ID))
	requireStatus(t, response, 201)
	var created savingView
	_ = json.Unmarshal(response.Body.Bytes(), &created)
	target := fmt.Sprintf("/api/savings/%d", created.ID)
	requireStatus(t, call(t, s, 42, "GET", target, ""), 403)
	requireStatus(t, call(t, s, 42, "POST", target+"/deposit", `{"amount":100}`), 403)
	ownerWish := call(t, s, 42, "GET", fmt.Sprintf("/api/wishes/%d", item.ID), "")
	if !strings.Contains(ownerWish.Body.String(), `"saving":null`) {
		t.Fatal("recipient sees personal saving")
	}
	for _, op := range []string{"deposit", "withdraw", "target"} {
		requireStatus(t, call(t, s, 43, "POST", target+"/"+op, `{"amount":1000}`), 200)
	}
	requireStatus(t, call(t, s, 43, "POST", target+"/deposit", `{"amount":9223372036854775807}`), 400)
	requireStatus(t, call(t, s, 43, "POST", target+"/complete", ""), 200)
	requireStatus(t, call(t, s, 43, "POST", target+"/deposit", `{"amount":1000}`), 409)
	shared, err := s.wishes.CreateWish(ctx, wish.CreateWishParams{CreatedBy: 1, Title: "Общий", Type: wish.Shared, Price: &price})
	if err != nil {
		t.Fatal(err)
	}
	response = call(t, s, 42, "POST", "/api/savings", fmt.Sprintf(`{"wish_id":%d}`, shared.ID))
	requireStatus(t, response, 201)
	_ = json.Unmarshal(response.Body.Bytes(), &created)
	target = fmt.Sprintf("/api/savings/%d", created.ID)
	requireStatus(t, call(t, s, 43, "POST", target+"/deposit", `{"amount":500}`), 200)
	requireStatus(t, call(t, s, 42, "POST", target+"/cancel", ""), 200)
}
func TestMiniAppInputAndAssets(t *testing.T) {
	s := setup(t)
	for _, body := range []string{`{"title":"X","actor_id":2}`, `{"title":"X"} {}`, `{"title":"X","price":1.2}`, `{"title":"X","type":"inactive"}`} {
		requireStatus(t, call(t, s, 42, "POST", "/api/wishes", body), 400)
	}
	for _, target := range []string{"/", "/app.js", "/app.css", "/healthz"} {
		w := httptest.NewRecorder()
		s.http.Handler.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
		requireStatus(t, w, 200)
		if strings.Contains(w.Body.String(), testToken) {
			t.Fatal("bot token leaked")
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("missing security headers")
		}
	}
	if s.http.Addr != "127.0.0.1:8080" {
		t.Fatalf("default server bind is public: %s", s.http.Addr)
	}
}

type photoTransport struct{}

func (photoTransport) Do(r *http.Request) (*http.Response, error) {
	result := `{"ok":true,"result":true}`
	switch path.Base(r.URL.Path) {
	case "sendPhoto":
		result = `{"ok":true,"result":{"message_id":5,"photo":[{"file_id":"new-photo","width":10,"height":10}]}}`
	case "getFile":
		result = `{"ok":true,"result":{"file_id":"new-photo","file_path":"photos/image.jpg"}}`
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
}
func TestMiniAppPhotoUpload(t *testing.T) {
	s := setup(t)
	ctx := context.Background()
	item, err := s.wishes.CreateWish(ctx, wish.CreateWishParams{CreatedBy: 1, Title: "С фото", Type: wish.Public})
	if err != nil {
		t.Fatal(err)
	}
	target := fmt.Sprintf("/api/wishes/%d/photos", item.ID)
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 10, 10))); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id     int64
		body   []byte
		status int
	}{{43, imageData.Bytes(), 403}, {42, []byte("not-image"), 400}, {42, imageData.Bytes(), 201}} {
		r := httptest.NewRequest("POST", target, bytes.NewReader(tc.body))
		r.Header.Set("Authorization", "tma "+signedData(t, tc.id, time.Now(), testToken))
		w := httptest.NewRecorder()
		s.http.Handler.ServeHTTP(w, r)
		requireStatus(t, w, tc.status)
	}
	loaded, err := s.wishes.GetForViewer(ctx, item.ID, 1)
	if err != nil || len(loaded.Photos()) != 1 {
		t.Fatalf("photo not persisted: %+v %v", loaded, err)
	}
	requireStatus(t, call(t, s, 42, "DELETE", target, ""), 200)
	loaded, _ = s.wishes.GetForViewer(ctx, item.ID, 1)
	if len(loaded.Photos()) != 0 {
		t.Fatal("photos not cleared")
	}
}
