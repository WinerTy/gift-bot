package miniapp

import (
	"bytes"
	"context"
	"giftBot/internal/domain/profile"
	"giftBot/internal/domain/wish"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

func (s *Server) uploadPhoto(w http.ResponseWriter, r *http.Request, p *profile.Model, item *wish.Model) {
	if !wish.CanEdit(item, p.ID) {
		apiError(w, 403, "Нет доступа к изменению фото.")
		return
	}
	if len(item.Photos()) >= wish.MaxPhotos {
		s.fail(w, wish.ErrTooManyPhotos)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		apiError(w, 413, "Фото должно быть не больше 5 МБ.")
		return
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width+cfg.Height > 10000 || cfg.Width > 20*cfg.Height || cfg.Height > 20*cfg.Width {
		apiError(w, 400, "Выберите фото JPEG или PNG обычных пропорций, до 10 000 пикселей по сумме сторон.")
		return
	}
	// Telegram is the photo store shared with the bot. The temporary upload is silent and removed.
	m, err := s.telegram.SendPhoto(r.Context(), &bot.SendPhotoParams{ChatID: p.TelegramID, DisableNotification: true, Photo: &models.InputFileUpload{Filename: "gift." + format, Data: bytes.NewReader(data)}})
	if err != nil {
		apiError(w, 502, "Telegram не принял фото. Попробуйте ещё раз.")
		return
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := s.telegram.DeleteMessage(ctx, &bot.DeleteMessageParams{ChatID: p.TelegramID, MessageID: m.ID}); err != nil {
			s.logger.Warn("failed to remove temporary photo upload", zap.Int("message_id", m.ID))
		}
	}()
	if len(m.Photo) == 0 {
		apiError(w, 502, "Telegram не вернул фото.")
		return
	}
	fileID := m.Photo[len(m.Photo)-1].FileID
	updated, err := s.wishes.AddPhoto(r.Context(), item.ID, p.ID, fileID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 201, viewWish(updated, p.ID))
}

func (s *Server) downloadPhoto(w http.ResponseWriter, r *http.Request, item *wish.Model, index string) {
	i, err := strconv.Atoi(index)
	photos := item.Photos()
	if err != nil || i < 0 || i >= len(photos) {
		apiError(w, 404, "Фото не найдено.")
		return
	}
	file, err := s.telegram.GetFile(r.Context(), &bot.GetFileParams{FileID: photos[i]})
	if err != nil {
		apiError(w, 502, "Не удалось загрузить фото из Telegram.")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, s.telegram.FileDownloadLink(file), nil)
	if err != nil {
		apiError(w, 502, "Не удалось загрузить фото.")
		return
	}
	resp, err := s.downloads.Do(req)
	if err != nil {
		apiError(w, 502, "Не удалось загрузить фото.")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		apiError(w, 502, "Фото временно недоступно.")
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (10<<20)+1))
	if err != nil || len(data) > 10<<20 {
		apiError(w, 502, "Не удалось загрузить фото.")
		return
	}
	ct := http.DetectContentType(data)
	if ct != "image/jpeg" && ct != "image/png" && ct != "image/webp" {
		apiError(w, 502, "Неподдерживаемый формат фото.")
		return
	}
	// Proxy bytes, never redirect: Telegram's download URL contains the bot token.
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
