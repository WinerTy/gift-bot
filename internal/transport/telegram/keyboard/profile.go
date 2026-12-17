package keyboard

import (
	"giftBot/internal/domain/profile"

	"github.com/go-telegram/bot/models"
)

const (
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

// MainMenu строит основную нижнюю клавиатуру бота.
func MainMenu() *models.ReplyKeyboardMarkup {
	return &models.ReplyKeyboardMarkup{
		ResizeKeyboard: true,
		Keyboard: [][]models.KeyboardButton{
			{
				{Text: BtnAddWish},
			},
			{
				{Text: BtnMyWishes},
				{Text: BtnPartnerWishes},
			},
			{
				{Text: BtnSharedWishes},
				{Text: BtnSavings},
			},
			{
				{Text: BtnMyProfile},
			},
		},
	}
}
