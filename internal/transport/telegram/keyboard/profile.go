package keyboard

import (
	"giftBot/internal/domain/profile"

	"github.com/go-telegram/bot/models"
)

const (
	CbMenu           = "menu:home"
	CbMenuMy         = "menu:my"
	CbMenuPartner    = "menu:partner"
	CbMenuShared     = "menu:shared"
	CbMenuSavings    = "menu:savings"
	CbMenuProfile    = "menu:profile"
	BtnMyWishes      = "🎁 Мои желания"
	BtnPartnerWishes = "💝 Желания партнёра"
	BtnSharedWishes  = "🤝 Общие желания"
	BtnSavings       = "🐷 Копилки"
	BtnAddWish       = "➕ Добавить желание"
	BtnMyProfile     = "👤 Профиль"
)

// SelectGender строит inline-клавиатуру выбора пола при создании профиля.
func SelectGender(prefix string) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{
				{Text: "👨 Мужской", CallbackData: prefix + string(profile.GenderMale)},
				{Text: "👩 Женский", CallbackData: prefix + string(profile.GenderFemale)},
			},
			{
				{Text: "Не указывать", CallbackData: prefix + string(profile.GenderUnknown)},
			},
		},
	}
}

// MainMenu uses callbacks so navigation can edit the current screen.
func MainMenu() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{{Text: BtnAddWish, CallbackData: CbWishAdd}},
		{{Text: BtnMyWishes, CallbackData: CbMenuMy}, {Text: BtnPartnerWishes, CallbackData: CbMenuPartner}},
		{{Text: BtnSharedWishes, CallbackData: CbMenuShared}, {Text: BtnSavings, CallbackData: CbMenuSavings}},
		{{Text: BtnMyProfile, CallbackData: CbMenuProfile}},
	}}
}
