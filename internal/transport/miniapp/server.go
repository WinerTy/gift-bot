package miniapp

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"giftBot/internal/config"
	"giftBot/internal/domain/profile"
	"giftBot/internal/domain/saving"
	"giftBot/internal/domain/wish"
	"giftBot/internal/transport/telegram/tgctx"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"go.uber.org/zap"
)

//go:embed web/*
var assets embed.FS

type Server struct {
	http      *http.Server
	cfg       config.Config
	profiles  *profile.Service
	wishes    *wish.Service
	savings   *saving.Service
	telegram  *bot.Bot
	logger    *zap.Logger
	downloads *http.Client
}

func New(cfg config.Config, profiles *profile.Service, wishes *wish.Service, savings *saving.Service, telegram *bot.Bot, logger *zap.Logger) *Server {
	s := &Server{cfg: cfg, profiles: profiles, wishes: wishes, savings: savings, telegram: telegram, logger: logger, downloads: &http.Client{Timeout: 20 * time.Second}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, map[string]bool{"ok": true}) })
	mux.Handle("/api/", s.authorize(http.HandlerFunc(s.api)))
	web, _ := fs.Sub(assets, "web")
	mux.Handle("/", http.FileServer(http.FS(web)))
	host := cfg.Http.Host
	if host == "" {
		host = "127.0.0.1"
	}
	s.http = &http.Server{Addr: net.JoinHostPort(host, strconv.Itoa(cfg.Http.Port)), Handler: s.secure(mux), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	return s
}

func (s *Server) Run(ctx context.Context) error {
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
			stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := s.http.Shutdown(stop); err != nil {
				s.logger.Error("mini app shutdown failed", zap.Error(err))
				_ = s.http.Close()
			}
		case <-done:
		}
	}()
	s.logger.Info("starting mini app HTTP server", zap.String("address", s.http.Addr))
	err := s.http.ListenAndServe()
	close(done)
	<-stopped
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' https://telegram.org; style-src 'self'; img-src 'self' blob:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors https://web.telegram.org https://*.telegram.org")
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("mini app panic", zap.Any("panic", recovered))
				apiError(w, 500, "Внутренняя ошибка. Повторите позже.")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type identityKey struct{}

func (s *Server) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != strings.TrimRight(s.cfg.MiniApp.URL, "/") {
			apiError(w, 403, "Недопустимый источник запроса.")
			return
		}
		auth := r.Header.Get("Authorization")
		if len(auth) > 16<<10 || !strings.HasPrefix(auth, "tma ") {
			apiError(w, 401, "Откройте приложение из Telegram.")
			return
		}
		data, err := bot.ValidateWebAppInitData(strings.TrimPrefix(auth, "tma "), s.cfg.Telegram.Token)
		if err == nil {
			err = data.CheckAuthDate(time.Hour)
		}
		if err != nil || data.User == nil || data.User.ID <= 0 || int64(data.AuthDate) > time.Now().Add(30*time.Second).Unix() {
			apiError(w, 401, "Сессия истекла. Закройте и снова откройте приложение.")
			return
		}
		if !s.profiles.IsAllowed(data.User.ID) {
			apiError(w, 403, "У вас нет доступа к этому боту.")
			return
		}
		p, err := s.profiles.GetByTelegramID(r.Context(), data.User.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		ctx := context.WithValue(r.Context(), identityKey{}, data.User)
		if p != nil {
			ctx = tgctx.WithProfile(ctx, p)
		}
		if p == nil && r.URL.Path != "/api/me" && r.URL.Path != "/api/profile" {
			apiError(w, 403, "Сначала создайте профиль.")
			return
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		apiError(w, 415, "Ожидается JSON.")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		apiError(w, 400, "Проверьте поля запроса.")
		return false
	}
	if err := d.Decode(new(any)); err != io.EOF {
		apiError(w, 400, "Ожидается один JSON-объект.")
		return false
	}
	return true
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func apiError(w http.ResponseWriter, status int, text string) {
	writeJSON(w, status, map[string]string{"error": text})
}
func (s *Server) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, wish.ErrAccessDenied), errors.Is(err, saving.ErrSavingAccessDenied):
		apiError(w, 403, "Нет доступа к этому подарку или копилке.")
	case errors.Is(err, wish.ErrWishNotFound), errors.Is(err, saving.ErrSavingNotFound):
		apiError(w, 404, "Подарок или копилка больше недоступны.")
	case errors.Is(err, wish.ErrAlreadyReserved), errors.Is(err, wish.ErrNotReservedByYou), errors.Is(err, saving.ErrWishReservedByOther):
		apiError(w, 409, "Подарок уже забронирован другим пользователем.")
	case errors.Is(err, wish.ErrEmptyTitle), errors.Is(err, wish.ErrTitleTooLong):
		apiError(w, 400, "Введите название от 1 до 128 символов.")
	case errors.Is(err, wish.ErrDescriptionTooLong):
		apiError(w, 400, "Описание должно быть не длиннее 2048 символов.")
	case errors.Is(err, wish.ErrInvalidLink):
		apiError(w, 400, "Ссылки должны начинаться с https:// или http://.")
	case errors.Is(err, wish.ErrTooManyPhotos):
		apiError(w, 400, "К подарку можно добавить не больше 10 фото.")
	case errors.Is(err, wish.ErrNegativePrice), errors.Is(err, saving.ErrInvalidAmount), errors.Is(err, saving.ErrInvalidTargetAmount):
		apiError(w, 400, "Проверьте сумму. Для копилки нужна сумма больше нуля.")
	case errors.Is(err, wish.ErrInvalidType), errors.Is(err, profile.ErrNotValidGender):
		apiError(w, 400, "Выберите допустимое значение.")
	case errors.Is(err, saving.ErrCannotSaveOwnPublicWish), errors.Is(err, saving.ErrCannotSavePrivateWish):
		apiError(w, 400, "Копить можно на подарок партнёра или общее желание.")
	case errors.Is(err, saving.ErrSavingNotActive):
		apiError(w, 409, "Копилка уже завершена.")
	case errors.Is(err, wish.ErrCannotReserveOwnWish), errors.Is(err, wish.ErrReserveOnlyPublic), errors.Is(err, wish.ErrNotReserved), errors.Is(err, wish.ErrPriorityOnlyForShared):
		apiError(w, 400, "Это действие недоступно для выбранного подарка.")
	default:
		s.logger.Error("mini app request failed", zap.Error(err))
		apiError(w, 500, "Не удалось сохранить изменения. Повторите позже.")
	}
}
