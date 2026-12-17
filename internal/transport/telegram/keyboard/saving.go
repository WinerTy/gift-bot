package keyboard

import (
	"fmt"
	"giftBot/internal/domain/saving"
	"giftBot/internal/domain/wish"
	"strconv"
	"strings"

	"github.com/go-telegram/bot/models"
)

const (
	PrefixSavingStart     = "sav:start:"    // sav:start:<wishID>
	PrefixSavingView      = "sav:view:"     // sav:view:<savingID>
	PrefixSavingList      = "sav:list:"     // sav:list:<page>
	PrefixSavingQuickAdd  = "sav:add:"      // sav:add:<savingID>:<rub>
	PrefixSavingInput     = "sav:in:"       // sav:in:<dep|sub|trg>:<savingID>
	PrefixSavingComplete  = "sav:done:"     // sav:done:<savingID>
	PrefixSavingCancelAsk = "sav:cancel:"   // sav:cancel:<savingID>
	PrefixSavingCancelOk  = "sav:cancelok:" // sav:cancelok:<savingID>
	CbSavingAbortInput    = "sav:abort"

	DefaultSavingsPerPage = 6
)

func SavingInputCancel(backCallback string) *models.InlineKeyboardMarkup {
	cb := CbSavingAbortInput
	if backCallback != "" {
		cb = backCallback
	}
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{
				{Text: "❌ Отмена", CallbackData: cb},
			},
		},
	}
}

func SavingCard(sav *saving.Model, wishOrigin string) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton

	if sav.Status == saving.StatusActive {
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: "+500 ₽", CallbackData: fmt.Sprintf("%s%d:500", PrefixSavingQuickAdd, sav.ID)},
			{Text: "+1 000 ₽", CallbackData: fmt.Sprintf("%s%d:1000", PrefixSavingQuickAdd, sav.ID)},
			{Text: "+5 000 ₽", CallbackData: fmt.Sprintf("%s%d:5000", PrefixSavingQuickAdd, sav.ID)},
		})
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: "➕ Своя сумма", CallbackData: fmt.Sprintf("%sdep:%d", PrefixSavingInput, sav.ID)},
			{Text: "➖ Списать", CallbackData: fmt.Sprintf("%ssub:%d", PrefixSavingInput, sav.ID)},
		})
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: "🎯 Изменить цель", CallbackData: fmt.Sprintf("%strg:%d", PrefixSavingInput, sav.ID)},
		})
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: "✅ Подарок куплен", CallbackData: fmt.Sprintf("%s%d", PrefixSavingComplete, sav.ID)},
			{Text: "🗑 Закрыть копилку", CallbackData: fmt.Sprintf("%s%d", PrefixSavingCancelAsk, sav.ID)},
		})
	}

	rows = append(rows, []models.InlineKeyboardButton{
		{Text: "🎁 К желанию", CallbackData: fmt.Sprintf("%s%s:%d:0", PrefixWishView, wishOrigin, sav.WishID)},
		{Text: "🐷 Все копилки", CallbackData: PrefixSavingList + "0"},
	})

	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func SavingCancelConfirm(savingID uint) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{
				{Text: "🗑 Да, закрыть", CallbackData: fmt.Sprintf("%s%d", PrefixSavingCancelOk, savingID)},
				{Text: "⬅️ Назад", CallbackData: fmt.Sprintf("%s%d", PrefixSavingView, savingID)},
			},
		},
	}
}

func SavingList(items []saving.Model, wishes map[uint]wish.Model, page int) (*models.InlineKeyboardMarkup, int) {
	perPage := DefaultSavingsPerPage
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

	rows := make([][]models.InlineKeyboardButton, 0, (end-start)+1)
	for _, s := range items[start:end] {
		title := fmt.Sprintf("Желание #%d", s.WishID)
		icon := "🐷 "
		if w, ok := wishes[s.WishID]; ok {
			title = TruncateRunes(w.Title, 24)
			if w.Type == wish.Shared && w.IsPriority {
				icon = "🔥 "
			} else if s.IsShared {
				icon = "🤝 "
			}
		} else if s.IsShared {
			icon = "🤝 "
		}

		label := fmt.Sprintf("%s%s — %s / %s (%d%%)",
			icon,
			title,
			s.SavedAmount.String(),
			s.TargetAmount.String(),
			s.ProgressPercent(),
		)
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: label, CallbackData: fmt.Sprintf("%s%d", PrefixSavingView, s.ID)},
		})
	}

	if totalPages > 1 {
		navRow := make([]models.InlineKeyboardButton, 0, 3)
		if page > 0 {
			navRow = append(navRow, models.InlineKeyboardButton{
				Text:         "⬅️",
				CallbackData: PrefixSavingList + strconv.Itoa(page-1),
			})
		}
		navRow = append(navRow, models.InlineKeyboardButton{
			Text:         fmt.Sprintf("%d / %d", page+1, totalPages),
			CallbackData: CbNoop,
		})
		if page < totalPages-1 {
			navRow = append(navRow, models.InlineKeyboardButton{
				Text:         "➡️",
				CallbackData: PrefixSavingList + strconv.Itoa(page+1),
			})
		}
		rows = append(rows, navRow)
	}

	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}, page
}

// ProgressBar рисует текстовую шкалу прогресса накопления.
func ProgressBar(percent int, width int) string {
	if width <= 0 {
		width = 10
	}
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	filled := percent * width / 100
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", width-filled) + "]"
}
