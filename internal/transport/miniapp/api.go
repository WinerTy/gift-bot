package miniapp

import (
	"context"
	"giftBot/internal/domain/money"
	"giftBot/internal/domain/profile"
	"giftBot/internal/domain/saving"
	"giftBot/internal/domain/wish"
	"giftBot/internal/transport/telegram/tgctx"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-telegram/bot"
)

type profileView struct {
	ID         uint           `json:"id"`
	Name       string         `json:"name"`
	TelegramID int64          `json:"telegram_id"`
	Gender     profile.Gender `json:"gender"`
}

func viewProfile(p *profile.Model) *profileView {
	if p == nil {
		return nil
	}
	return &profileView{p.ID, p.Name, p.TelegramID, p.Gender}
}

type wishView struct {
	ID           uint         `json:"id"`
	Title        string       `json:"title"`
	Description  string       `json:"description"`
	Links        []string     `json:"links"`
	Price        *money.Money `json:"price"`
	Type         wish.Type    `json:"type"`
	Photos       int          `json:"photos"`
	CanEdit      bool         `json:"can_edit"`
	IsOwner      bool         `json:"is_owner"`
	Priority     bool         `json:"priority"`
	Reserved     bool         `json:"reserved"`
	ReservedByMe bool         `json:"reserved_by_me"`
}

func viewWish(w *wish.Model, actor uint) wishView {
	v := wishView{ID: w.ID, Title: w.Title, Description: w.Description, Links: w.ExternalLinks, Price: w.Price, Type: w.Type, Photos: len(w.Photos()), CanEdit: wish.CanEdit(w, actor), IsOwner: w.CreatedBy == actor, Priority: w.IsPriority}
	// Reservation details must not spoil the recipient's surprise.
	if w.CreatedBy != actor {
		v.Reserved = w.IsReserved()
		v.ReservedByMe = w.IsReservedBy(actor)
	}
	return v
}

type savingView struct {
	ID            uint               `json:"id"`
	WishID        uint               `json:"wish_id"`
	Title         string             `json:"title"`
	Shared        bool               `json:"shared"`
	Target        money.Money        `json:"target"`
	Saved         money.Money        `json:"saved"`
	Status        saving.Status      `json:"status"`
	Contributions []contributionView `json:"contributions,omitempty"`
}
type contributionView struct {
	Name   string      `json:"name"`
	Amount money.Money `json:"amount"`
}

func (s *Server) viewSaving(ctx context.Context, m *saving.Model, cs []saving.Contribution, actor uint) savingView {
	title := "Подарок"
	if w, err := s.wishes.GetForViewer(ctx, m.WishID, actor); err == nil {
		title = w.Title
	}
	v := savingView{ID: m.ID, WishID: m.WishID, Title: title, Shared: m.IsShared, Target: m.TargetAmount, Saved: m.SavedAmount, Status: m.Status}
	for _, c := range cs {
		name := "Участник"
		if p, err := s.profiles.GetByID(ctx, c.ProfileID); err == nil && p != nil {
			name = p.Name
		}
		v.Contributions = append(v.Contributions, contributionView{name, c.Amount})
	}
	return v
}

type wishInput struct {
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Links       []string     `json:"links"`
	Price       *money.Money `json:"price"`
	Type        wish.Type    `json:"type"`
}

func (v wishInput) params(actor uint) wish.CreateWishParams {
	return wish.CreateWishParams{CreatedBy: actor, Title: v.Title, Description: v.Description, ExternalLinks: v.Links, Price: v.Price, Type: v.Type}
}

func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _ := tgctx.Profile(ctx)
	if r.URL.Path == "/api/me" && r.Method == http.MethodGet {
		writeJSON(w, 200, map[string]any{"profile": viewProfile(p)})
		return
	}
	if r.URL.Path == "/api/profile" && r.Method == http.MethodPost {
		if p != nil {
			writeJSON(w, 200, viewProfile(p))
			return
		}
		var input struct {
			Gender string `json:"gender"`
		}
		if !decode(w, r, &input) {
			return
		}
		u := ctx.Value(identityKey{}).(*bot.WebAppUser)
		name := strings.TrimSpace(u.FirstName + " " + u.LastName)
		if name == "" {
			name = "Пользователь"
		}
		created, err := s.profiles.CreateProfile(ctx, profile.CreateProfileParams{TelegramID: u.ID, Name: name, Gender: input.Gender})
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 201, viewProfile(created))
		return
	}
	if p == nil {
		apiError(w, 403, "Сначала создайте профиль.")
		return
	}
	if r.URL.Path == "/api/wishes" {
		switch r.Method {
		case http.MethodGet:
			var items []wish.Model
			var err error
			switch r.URL.Query().Get("scope") {
			case "", "my":
				items, err = s.wishes.ListMyWishes(ctx, p.ID)
			case "partner":
				items, err = s.wishes.ListPartnerWishes(ctx, p.ID)
			case "shared":
				items, err = s.wishes.ListSharedWishes(ctx)
			default:
				apiError(w, 400, "Неизвестный список.")
				return
			}
			if err != nil {
				s.fail(w, err)
				return
			}
			views := make([]wishView, 0, len(items))
			for i := range items {
				views = append(views, viewWish(&items[i], p.ID))
			}
			writeJSON(w, 200, views)
			return
		case http.MethodPost:
			var input wishInput
			if !decode(w, r, &input) {
				return
			}
			if !validMoney(w, input.Price) {
				return
			}
			item, err := s.wishes.CreateWish(ctx, input.params(p.ID))
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 201, viewWish(item, p.ID))
			return
		}
	}
	if r.URL.Path == "/api/savings" {
		switch r.Method {
		case http.MethodGet:
			items, err := s.savings.ListActiveForUser(ctx, p.ID)
			if err != nil {
				s.fail(w, err)
				return
			}
			views := make([]savingView, 0, len(items))
			for i := range items {
				views = append(views, s.viewSaving(ctx, &items[i], nil, p.ID))
			}
			writeJSON(w, 200, views)
			return
		case http.MethodPost:
			var input struct {
				WishID uint        `json:"wish_id"`
				Target money.Money `json:"target"`
			}
			if !decode(w, r, &input) {
				return
			}
			if !validMoney(w, &input.Target) {
				return
			}
			m, err := s.savings.StartSaving(ctx, saving.StartSavingParams{WishID: input.WishID, ActorID: p.ID, TargetAmount: input.Target})
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 201, s.viewSaving(ctx, m, nil, p.ID))
			return
		}
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 3 {
		apiError(w, 404, "Не найдено.")
		return
	}
	id64, err := strconv.ParseUint(parts[2], 10, 32)
	if err != nil || id64 == 0 {
		apiError(w, 400, "Некорректный идентификатор.")
		return
	}
	id := uint(id64)
	switch parts[1] {
	case "wishes":
		s.wishAPI(w, r, p, id, parts[3:])
	case "savings":
		s.savingAPI(w, r, p, id, parts[3:])
	default:
		apiError(w, 404, "Не найдено.")
	}
}

func (s *Server) wishAPI(w http.ResponseWriter, r *http.Request, p *profile.Model, id uint, tail []string) {
	ctx := r.Context()
	item, err := s.wishes.GetForViewer(ctx, id, p.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(tail) == 0 {
		switch r.Method {
		case http.MethodGet:
			sav, cs, err := s.savings.GetForWish(ctx, item, p.ID)
			if err != nil {
				s.fail(w, err)
				return
			}
			var v *savingView
			if sav != nil {
				tmp := s.viewSaving(ctx, sav, cs, p.ID)
				v = &tmp
			}
			writeJSON(w, 200, map[string]any{"wish": viewWish(item, p.ID), "saving": v})
			return
		case http.MethodPut:
			var input wishInput
			if !decode(w, r, &input) {
				return
			}
			if !validMoney(w, input.Price) {
				return
			}
			updated, err := s.wishes.UpdateDetails(ctx, id, p.ID, input.params(p.ID))
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 200, viewWish(updated, p.ID))
			return
		case http.MethodDelete:
			if err := s.wishes.Archive(ctx, id, p.ID); err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
	}
	if len(tail) == 1 && r.Method == http.MethodPost {
		var updated *wish.Model
		switch tail[0] {
		case "reserve":
			updated, err = s.wishes.Reserve(ctx, id, p.ID)
		case "unreserve":
			updated, err = s.wishes.Unreserve(ctx, id, p.ID)
		case "priority":
			updated, err = s.wishes.TogglePriority(ctx, id, p.ID)
		case "photos":
			s.uploadPhoto(w, r, p, item)
			return
		default:
			apiError(w, 404, "Не найдено.")
			return
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, viewWish(updated, p.ID))
		return
	}
	if len(tail) == 1 && tail[0] == "photos" && r.Method == http.MethodDelete {
		updated, err := s.wishes.UpdatePhotos(ctx, id, p.ID, nil)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, viewWish(updated, p.ID))
		return
	}
	if len(tail) == 2 && tail[0] == "photos" && r.Method == http.MethodGet {
		s.downloadPhoto(w, r, item, tail[1])
		return
	}
	apiError(w, 405, "Метод не поддерживается.")
}

func (s *Server) savingAPI(w http.ResponseWriter, r *http.Request, p *profile.Model, id uint, tail []string) {
	ctx := r.Context()
	if len(tail) == 0 && r.Method == http.MethodGet {
		m, cs, err := s.savings.GetByID(ctx, id, p.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, 200, s.viewSaving(ctx, m, cs, p.ID))
		return
	}
	if len(tail) == 1 && r.Method == http.MethodPost {
		var m *saving.Model
		var err error
		switch tail[0] {
		case "deposit", "withdraw", "target":
			var input struct {
				Amount money.Money `json:"amount"`
			}
			if !decode(w, r, &input) {
				return
			}
			if !validMoney(w, &input.Amount) {
				return
			}
			switch tail[0] {
			case "deposit":
				m, err = s.savings.Deposit(ctx, id, p.ID, input.Amount)
			case "withdraw":
				m, err = s.savings.Withdraw(ctx, id, p.ID, input.Amount)
			case "target":
				m, err = s.savings.UpdateTarget(ctx, id, p.ID, input.Amount)
			}
		case "complete":
			m, err = s.savings.Complete(ctx, id, p.ID)
		case "cancel":
			err = s.savings.Cancel(ctx, id, p.ID)
		default:
			apiError(w, 404, "Не найдено.")
			return
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		if m == nil {
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
		writeJSON(w, 200, s.viewSaving(ctx, m, nil, p.ID))
		return
	}
	apiError(w, 405, "Метод не поддерживается.")
}

// Amounts cross the API boundary in kopecks; cap them before domain arithmetic.
const maxMoney money.Money = 100_000_000_00

func validMoney(w http.ResponseWriter, m *money.Money) bool {
	if m != nil && (*m < 0 || *m > maxMoney) {
		apiError(w, 400, "Сумма должна быть от 0 до 100 000 000 ₽.")
		return false
	}
	return true
}
