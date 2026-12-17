package saving_test

import (
	"context"
	"errors"
	"giftBot/internal/domain/money"
	"giftBot/internal/domain/saving"
	"giftBot/internal/domain/wish"
	"giftBot/internal/persistence/sqlite"
	"testing"

	glebarez "github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func setupServices(t *testing.T) (*wish.Service, *saving.Service) {
	t.Helper()
	db, err := gorm.Open(glebarez.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&wish.Model{}, &saving.Model{}, &saving.Entry{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	wishRepo := sqlite.NewWishRepository(db, zap.NewNop())
	savingRepo := sqlite.NewSavingRepository(db, zap.NewNop())

	wishSrv := wish.NewService(wishRepo, zap.NewNop())
	savingSrv := saving.NewService(savingRepo, wishSrv, zap.NewNop())
	return wishSrv, savingSrv
}

func TestPersonalSavingPrivacyAndAutoReserve(t *testing.T) {
	wishSrv, savingSrv := setupServices(t)
	ctx := context.Background()

	const (
		author  uint = 1
		partner uint = 2
	)

	price := money.FromRubles(10000)
	w, err := wishSrv.CreateWish(ctx, wish.CreateWishParams{
		CreatedBy: author,
		Title:     "Часы",
		Price:     &price,
		Type:      wish.Public,
	})
	if err != nil {
		t.Fatalf("create wish: %v", err)
	}

	// Автор не может открыть личную копилку на своё Public желание
	if _, err := savingSrv.StartSaving(ctx, saving.StartSavingParams{
		WishID:  w.ID,
		ActorID: author,
	}); !errors.Is(err, saving.ErrCannotSaveOwnPublicWish) {
		t.Fatalf("expected ErrCannotSaveOwnPublicWish, got %v", err)
	}

	// Партнёр начинает копить — копилка создаётся с ценой подарка и подарок бронируется
	sav, err := savingSrv.StartSaving(ctx, saving.StartSavingParams{
		WishID:  w.ID,
		ActorID: partner,
	})
	if err != nil {
		t.Fatalf("start saving: %v", err)
	}
	if sav.TargetAmount != price || sav.IsShared {
		t.Fatalf("unexpected saving: %+v", sav)
	}

	reloadedWish, _ := wishSrv.GetForViewer(ctx, w.ID, partner)
	if !reloadedWish.IsReservedBy(partner) {
		t.Fatalf("expected wish auto-reserved by partner")
	}

	// Пополнение и защита от ухода в минус
	sav, err = savingSrv.Deposit(ctx, sav.ID, partner, money.FromRubles(4000))
	if err != nil || sav.SavedAmount.Rubles() != 4000 || sav.ProgressPercent() != 40 {
		t.Fatalf("unexpected deposit state: %+v err=%v", sav, err)
	}

	sav, err = savingSrv.Withdraw(ctx, sav.ID, partner, money.FromRubles(10000))
	if err != nil || sav.SavedAmount != 0 {
		t.Fatalf("expected saved amount clamped to 0, got %+v err=%v", sav, err)
	}

	// Автор не видит чужую личную копилку (сюрприз сохранён)
	authorView, _, err := savingSrv.GetForWish(ctx, reloadedWish, author)
	if err != nil || authorView != nil {
		t.Fatalf("author must not see partner personal saving, got %+v err=%v", authorView, err)
	}
	if _, _, err := savingSrv.GetByID(ctx, sav.ID, author); !errors.Is(err, saving.ErrSavingAccessDenied) {
		t.Fatalf("expected ErrSavingAccessDenied for author, got %v", err)
	}
}

func TestSharedSavingBothPartnersContribute(t *testing.T) {
	wishSrv, savingSrv := setupServices(t)
	ctx := context.Background()

	const (
		partnerA uint = 1
		partnerB uint = 2
	)

	price := money.FromRubles(30000)
	sharedWish, err := wishSrv.CreateWish(ctx, wish.CreateWishParams{
		CreatedBy: partnerA,
		Title:     "Кофемашина",
		Price:     &price,
		Type:      wish.Shared,
	})
	if err != nil {
		t.Fatalf("create shared wish: %v", err)
	}

	// Оба партнёра попадают в одну общую копилку
	savA, err := savingSrv.StartSaving(ctx, saving.StartSavingParams{
		WishID:  sharedWish.ID,
		ActorID: partnerA,
	})
	if err != nil {
		t.Fatalf("partnerA start shared saving: %v", err)
	}
	savB, err := savingSrv.StartSaving(ctx, saving.StartSavingParams{
		WishID:  sharedWish.ID,
		ActorID: partnerB,
	})
	if err != nil {
		t.Fatalf("partnerB join shared saving: %v", err)
	}
	if savA.ID != savB.ID || !savA.IsShared {
		t.Fatalf("expected single shared saving, got %d and %d", savA.ID, savB.ID)
	}

	// Оба пополняют общую копилку
	if _, err := savingSrv.Deposit(ctx, savA.ID, partnerA, money.FromRubles(12000)); err != nil {
		t.Fatalf("partnerA deposit: %v", err)
	}
	updated, err := savingSrv.Deposit(ctx, savA.ID, partnerB, money.FromRubles(8000))
	if err != nil {
		t.Fatalf("partnerB deposit: %v", err)
	}
	if updated.SavedAmount.Rubles() != 20000 || updated.Remaining().Rubles() != 10000 {
		t.Fatalf("expected 20000 saved and 10000 remaining, got %+v", updated)
	}

	// Оба видят общую копилку и разбивку вкладов
	got, contribs, err := savingSrv.GetForWish(ctx, sharedWish, partnerA)
	if err != nil || got == nil || len(contribs) != 2 {
		t.Fatalf("expected 2 contributions, got %+v err=%v", contribs, err)
	}
	if contribs[0].ProfileID != partnerA || contribs[0].Amount.Rubles() != 12000 {
		t.Fatalf("unexpected first contribution: %+v", contribs[0])
	}
	if contribs[1].ProfileID != partnerB || contribs[1].Amount.Rubles() != 8000 {
		t.Fatalf("unexpected second contribution: %+v", contribs[1])
	}
}
