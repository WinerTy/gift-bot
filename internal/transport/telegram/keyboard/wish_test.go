package keyboard

import (
	"giftBot/internal/domain/wish"
	"testing"

	"github.com/go-telegram/bot/models"
	"gorm.io/gorm"
)

func hasCallback(markup *models.InlineKeyboardMarkup, data string) bool {
	for _, row := range markup.InlineKeyboard {
		for _, button := range row {
			if button.CallbackData == data {
				return true
			}
		}
	}
	return false
}

func TestWishPhotoButtons(t *testing.T) {
	item := &wish.Model{Model: gorm.Model{ID: 7}, CreatedBy: 1, Type: wish.Public}
	for _, fileID := range []string{"", "telegram-photo"} {
		item.PhotoFileID = fileID
		card := WishCard(WishCardActions{Wish: item, ViewerID: 1, Origin: OriginMy})
		if hasCallback(card, PrefixWishPhoto+"my:7:0") != (fileID != "") {
			t.Fatalf("photo button visibility is wrong for fileID=%q", fileID)
		}
	}
	for _, photos := range [][]string{nil, {"first"}, {"first", "second"}} {
		item.PhotoFileID = ""
		item.PhotoFileIDs = photos
		card := WishCard(WishCardActions{Wish: item, ViewerID: 1, Origin: OriginMy})
		if hasCallback(card, PrefixWishPhoto+"my:7:0") != (len(photos) > 0) {
			t.Fatalf("photo collection button visibility is wrong: %v", photos)
		}
	}
	if !hasCallback(WishEditMenu(item, 1, OriginMy, 0), PrefixWishEditField+"photo:my:7:0") {
		t.Fatal("edit menu has no photo action")
	}
	clear := WishPhotoEdit(OriginMy, 7, 0)
	if !hasCallback(clear, PrefixWishView+"my:7:0") || !hasCallback(clear, PrefixWishEditClear+"photo:my:7:0") {
		t.Fatal("photo editing needs Done and remove-all actions")
	}
	if clear.InlineKeyboard[1][0].Text != "🗑 Удалить все фото" {
		t.Fatal("photo removal has an unclear label")
	}
}

func TestPhotoInputOffersDoneAfterUploading(t *testing.T) {
	for _, count := range []int{1, wish.MaxPhotos} {
		markup := WishPhotoInput(count)
		if markup.InlineKeyboard[0][0].Text != "✅ Готово" || !hasCallback(markup, CbWishSkipPhoto) || !hasCallback(markup, CbWishCancel) {
			t.Fatalf("photo step has no completion/cancel buttons: %+v", markup)
		}
	}
	if !hasCallback(WishPhotoInput(0), CbWishSkipPhoto) {
		t.Fatal("empty photo step cannot be skipped")
	}
}

func TestOptionalStepsOfferSkipFinishAndCancel(t *testing.T) {
	for _, skip := range []string{CbWishSkipDesc, CbWishSkipPrice, CbWishSkipLinks, CbWishSkipPhoto} {
		markup := WishSkipOrCancel(skip)
		for _, action := range []string{skip, CbWishFinishDetails, CbWishCancel} {
			if !hasCallback(markup, action) {
				t.Fatalf("step %q has no action %q", skip, action)
			}
		}
	}
}
