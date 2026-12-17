package keyboard

import (
	"fmt"
	"giftBot/internal/domain/saving"
	"giftBot/internal/domain/wish"
	"unicode/utf8"

	"github.com/go-telegram/bot/models"
)

const (
	OriginMy      = "my"
	OriginPartner = "pt"
	OriginShared  = "sh"

	CbWishAdd            = "wish:add"
	CbWishCancel         = "wish:create:cancel"
	CbWishSkipDesc       = "wish:create:skip_desc"
	CbWishSkipPrice      = "wish:create:skip_price"
	CbWishSkipLinks      = "wish:create:skip_links"
	CbWishSkipPhoto      = "wish:create:skip_photo"
	CbWishFinishDetails  = "wish:create:finish_details"
	PrefixWishPhoto      = "wish:photo:"
	CbNoop               = "wish:noop"
	PrefixWishCreateType = "wish:create:type:"

	PrefixWishPage      = "wish:page:"  // wish:page:<origin>:<page>
	PrefixWishView      = "wish:view:"  // wish:view:<origin>:<wishID>:<page>
	PrefixWishPriority  = "wish:prio:"  // wish:prio:<origin>:<wishID>:<page>
	PrefixWishReserve   = "wish:rsv:"   // wish:rsv:<origin>:<wishID>:<page>
	PrefixWishEditMenu  = "wish:edit:"  // wish:edit:<origin>:<wishID>:<page>
	PrefixWishEditField = "wish:ef:"    // wish:ef:<field>:<origin>:<wishID>:<page>
	PrefixWishEditClear = "wish:ec:"    // wish:ec:<field>:<origin>:<wishID>:<page>
	PrefixWishEditType  = "wish:et:"    // wish:et:<type>:<origin>:<wishID>:<page>
	PrefixWishDeleteAsk = "wish:del:"   // wish:del:<origin>:<wishID>:<page>
	PrefixWishDeleteOk  = "wish:delok:" // wish:delok:<origin>:<wishID>:<page>

	DefaultWishesPerPage = 6
)

func WishCancel() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{
				{Text: "❌ Отмена", CallbackData: CbWishCancel},
			},
		},
	}
}

func WishSkipOrCancel(skipCallback string) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{
				{Text: "⏭ Пропустить", CallbackData: skipCallback},
			},
			{
				{Text: "✅ Перейти к сохранению", CallbackData: CbWishFinishDetails},
			},
			{
				{Text: "❌ Отмена", CallbackData: CbWishCancel},
			},
		},
	}
}

func WishSelectType() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{
				{Text: "💝 Видно партнёру", CallbackData: PrefixWishCreateType + string(wish.Public)},
			},
			{
				{Text: "🤝 Для нас двоих", CallbackData: PrefixWishCreateType + string(wish.Shared)},
			},
			{
				{Text: "🔒 Только мне", CallbackData: PrefixWishCreateType + string(wish.Private)},
			},
			{
				{Text: "❌ Отмена", CallbackData: CbWishCancel},
			},
		},
	}
}

// WishList строит постраничный inline-список желаний.
func WishList(
	items []wish.Model,
	origin string,
	viewerID uint,
	page int,
	showAddButton bool,
) (*models.InlineKeyboardMarkup, int) {
	perPage := DefaultWishesPerPage
	totalPages := (len(items) + perPage - 1) / perPage
	if totalPages == 0 {
		totalPages = 1
	}
	if page < 0 {
		page = 0
	}
	if page >= totalPages {
		page = totalPages - 1
	}

	start := page * perPage
	end := start + perPage
	if end > len(items) {
		end = len(items)
	}

	rows := make([][]models.InlineKeyboardButton, 0, (end-start)+2)
	for _, w := range items[start:end] {
		label := formatWishButtonLabel(w, origin, viewerID)
		cbData := fmt.Sprintf("%s%s:%d:%d", PrefixWishView, origin, w.ID, page)
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: label, CallbackData: cbData},
		})
	}

	if totalPages > 1 {
		navRow := make([]models.InlineKeyboardButton, 0, 3)
		if page > 0 {
			navRow = append(navRow, models.InlineKeyboardButton{
				Text:         "⬅️",
				CallbackData: fmt.Sprintf("%s%s:%d", PrefixWishPage, origin, page-1),
			})
		}
		navRow = append(navRow, models.InlineKeyboardButton{
			Text:         fmt.Sprintf("%d / %d", page+1, totalPages),
			CallbackData: CbNoop,
		})
		if page < totalPages-1 {
			navRow = append(navRow, models.InlineKeyboardButton{
				Text:         "➡️",
				CallbackData: fmt.Sprintf("%s%s:%d", PrefixWishPage, origin, page+1),
			})
		}
		rows = append(rows, navRow)
	}

	if showAddButton {
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: "➕ Добавить желание", CallbackData: CbWishAdd},
		})
	}

	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}, page
}

type WishCardActions struct {
	Wish       *wish.Model
	ViewerID   uint
	Origin     string
	Page       int
	ActiveSave *saving.Model
}

// WishCard строит клавиатуру действий под карточкой желания.
func WishCard(act WishCardActions) *models.InlineKeyboardMarkup {
	w := act.Wish
	ctxSuffix := fmt.Sprintf("%s:%d:%d", act.Origin, w.ID, act.Page)
	var rows [][]models.InlineKeyboardButton
	if count := len(w.Photos()); count > 0 {
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: fmt.Sprintf("📷 Посмотреть фото (%d)", count), CallbackData: PrefixWishPhoto + ctxSuffix},
		})
	}

	// 1. Приоритет / актуальность (только для Shared желаний — доступно обоим партнёрам)
	if w.Type == wish.Shared {
		prioText := "🔥 Сделать актуальным"
		if w.IsPriority {
			prioText = "❄️ Убрать актуальность"
		}
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: prioText, CallbackData: PrefixWishPriority + ctxSuffix},
		})
	}

	// 2. Бронирование (только для чужих Public желаний)
	if w.Type == wish.Public && w.CreatedBy != act.ViewerID {
		if w.ReservedBy == nil {
			rows = append(rows, []models.InlineKeyboardButton{
				{Text: "📌 Забронировать", CallbackData: PrefixWishReserve + ctxSuffix},
			})
		} else if *w.ReservedBy == act.ViewerID {
			rows = append(rows, []models.InlineKeyboardButton{
				{Text: "✖️ Снять бронь", CallbackData: PrefixWishReserve + ctxSuffix},
			})
		}
	}

	// 3. Накопления (для Shared — обоим партнёрам; для Public — не автору, если не занято другим)
	canSave := w.Type == wish.Shared ||
		(w.Type == wish.Public && w.CreatedBy != act.ViewerID && (w.ReservedBy == nil || *w.ReservedBy == act.ViewerID))
	if canSave {
		if act.ActiveSave != nil && act.ActiveSave.Status != saving.StatusCancelled {
			btnLabel := fmt.Sprintf("🐷 Копилка (%d%%)", act.ActiveSave.ProgressPercent())
			if act.ActiveSave.Status == saving.StatusCompleted {
				btnLabel = "🐷 Копилка (✅ накоплено)"
			}
			rows = append(rows, []models.InlineKeyboardButton{
				{Text: btnLabel, CallbackData: fmt.Sprintf("%s%d", PrefixSavingView, act.ActiveSave.ID)},
			})
		} else {
			startText := "🐷 Начать копить"
			if w.Type == wish.Shared {
				startText = "🐷 Начать копить вместе"
			}
			rows = append(rows, []models.InlineKeyboardButton{
				{Text: startText, CallbackData: fmt.Sprintf("%s%d", PrefixSavingStart, w.ID)},
			})
		}
	}

	// 4. Редактирование и удаление
	if wish.CanEdit(w, act.ViewerID) {
		editRow := []models.InlineKeyboardButton{
			{Text: "✏️ Редактировать", CallbackData: PrefixWishEditMenu + ctxSuffix},
		}
		if w.CreatedBy == act.ViewerID {
			editRow = append(editRow, models.InlineKeyboardButton{
				Text:         "🗑 Удалить",
				CallbackData: PrefixWishDeleteAsk + ctxSuffix,
			})
		}
		rows = append(rows, editRow)
	}

	// 5. Возврат к списку
	rows = append(rows, []models.InlineKeyboardButton{
		{
			Text:         "⬅️ К списку",
			CallbackData: fmt.Sprintf("%s%s:%d", PrefixWishPage, act.Origin, act.Page),
		},
	})

	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func WishBackToCard(origin string, wishID uint, page int) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{
				{
					Text:         "⬅️ К карточке",
					CallbackData: fmt.Sprintf("%s%s:%d:%d", PrefixWishView, origin, wishID, page),
				},
			},
		},
	}
}

func WishEditMenu(w *wish.Model, viewerID uint, origin string, page int) *models.InlineKeyboardMarkup {
	suffix := fmt.Sprintf("%s:%d:%d", origin, w.ID, page)
	rows := [][]models.InlineKeyboardButton{
		{
			{Text: "✏️ Название", CallbackData: PrefixWishEditField + "title:" + suffix},
			{Text: "📝 Описание", CallbackData: PrefixWishEditField + "desc:" + suffix},
		},
		{
			{Text: "💰 Цена", CallbackData: PrefixWishEditField + "price:" + suffix},
			{Text: "🔗 Ссылки", CallbackData: PrefixWishEditField + "links:" + suffix},
		},
		{
			{Text: "📷 Фото", CallbackData: PrefixWishEditField + "photo:" + suffix},
		},
	}
	if w.CreatedBy == viewerID {
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: "👁 Кто видит подарок", CallbackData: PrefixWishEditField + "type:" + suffix},
		})
	}
	rows = append(rows, []models.InlineKeyboardButton{
		{Text: "⬅️ Назад к карточке", CallbackData: PrefixWishView + suffix},
	})
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func WishPhotoInput(count int) *models.InlineKeyboardMarkup {
	if count == 0 {
		return WishSkipOrCancel(CbWishSkipPhoto)
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{{Text: "✅ Готово", CallbackData: CbWishSkipPhoto}},
		{{Text: "❌ Отмена", CallbackData: CbWishCancel}},
	}}
}

func WishPhotoEdit(origin string, wishID uint, page int) *models.InlineKeyboardMarkup {
	suffix := fmt.Sprintf("%s:%d:%d", origin, wishID, page)
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{{Text: "✅ Готово", CallbackData: PrefixWishView + suffix}},
		{{Text: "🗑 Удалить все фото", CallbackData: PrefixWishEditClear + "photo:" + suffix}},
	}}
}

func WishEditPromptCancel(clearCallback string, backEditCallback string) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	if clearCallback != "" {
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: "🧹 Очистить поле", CallbackData: clearCallback},
		})
	}
	rows = append(rows, []models.InlineKeyboardButton{
		{Text: "⬅️ Отмена", CallbackData: backEditCallback},
	})
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func WishEditTypeSelect(origin string, wishID uint, page int) *models.InlineKeyboardMarkup {
	suffix := fmt.Sprintf("%s:%d:%d", origin, wishID, page)
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{
				{Text: "💝 Видно партнёру", CallbackData: PrefixWishEditType + string(wish.Public) + ":" + suffix},
			},
			{
				{Text: "🤝 Для нас двоих", CallbackData: PrefixWishEditType + string(wish.Shared) + ":" + suffix},
			},
			{
				{Text: "🔒 Только мне", CallbackData: PrefixWishEditType + string(wish.Private) + ":" + suffix},
			},
			{
				{Text: "⬅️ Назад", CallbackData: PrefixWishEditMenu + suffix},
			},
		},
	}
}

func WishDeleteConfirm(origin string, wishID uint, page int) *models.InlineKeyboardMarkup {
	suffix := fmt.Sprintf("%s:%d:%d", origin, wishID, page)
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{
				{Text: "🗑 Да, удалить", CallbackData: PrefixWishDeleteOk + suffix},
				{Text: "⬅️ Отмена", CallbackData: PrefixWishView + suffix},
			},
		},
	}
}

func formatWishButtonLabel(w wish.Model, origin string, viewerID uint) string {
	var icon string
	switch {
	case w.Type == wish.Shared && w.IsPriority:
		icon = "🔥 "
	case w.Type == wish.Shared:
		icon = "🤝 "
	case origin == OriginPartner && w.IsReservedBy(viewerID):
		icon = "📌 "
	case origin == OriginPartner && w.IsReserved():
		icon = "🔒 "
	case origin == OriginMy && w.Type == wish.Private:
		icon = "🔒 "
	case origin == OriginMy:
		icon = "🌐 "
	default:
		icon = "🎁 "
	}

	title := TruncateRunes(w.Title, 30)
	if w.Price != nil {
		return fmt.Sprintf("%s%s — %s", icon, title, w.Price.String())
	}
	return icon + title
}

func TruncateRunes(s string, maxLen int) string {
	if utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxLen-1]) + "…"
}
