package wish_test

import (
	"context"
	"errors"
	"giftBot/internal/domain/money"
	"giftBot/internal/domain/wish"
	"giftBot/internal/persistence/sqlite"
	"testing"

	glebarez "github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func setupWishService(t *testing.T) *wish.Service {
	t.Helper()
	db, err := gorm.Open(glebarez.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open in-memory sqlite: %v", err)
	}
	if err := db.AutoMigrate(&wish.Model{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	repo := sqlite.NewWishRepository(db, zap.NewNop())
	return wish.NewService(repo, zap.NewNop())
}

func TestWishCreateAndVisibility(t *testing.T) {
	srv := setupWishService(t)
	ctx := context.Background()

	const (
		userA uint = 1
		userB uint = 2
	)

	price := money.FromRubles(3500)
	pubWish, err := srv.CreateWish(ctx, wish.CreateWishParams{
		CreatedBy:     userA,
		Title:         "Наушники",
		Description:   "Чёрные, беспроводные",
		ExternalLinks: []string{"https://example.com/headphones"},
		Price:         &price,
		Type:          wish.Public,
	})
	if err != nil {
		t.Fatalf("create public wish: %v", err)
	}
	if pubWish.Price == nil || pubWish.Price.Rubles() != 3500 {
		t.Fatalf("unexpected price: %+v", pubWish.Price)
	}

	privWish, err := srv.CreateWish(ctx, wish.CreateWishParams{
		CreatedBy: userA,
		Title:     "Личная заметка",
		Type:      wish.Private,
	})
	if err != nil {
		t.Fatalf("create private wish: %v", err)
	}

	myWishes, err := srv.ListMyWishes(ctx, userA)
	if err != nil || len(myWishes) != 2 {
		t.Fatalf("expected 2 own wishes, got len=%d err=%v", len(myWishes), err)
	}

	partnerWishes, err := srv.ListPartnerWishes(ctx, userB)
	if err != nil || len(partnerWishes) != 1 || partnerWishes[0].ID != pubWish.ID {
		t.Fatalf("expected only public wish for partner, got %+v err=%v", partnerWishes, err)
	}

	if _, err = srv.GetForViewer(ctx, privWish.ID, userB); !errors.Is(err, wish.ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for private wish, got %v", err)
	}
}

func TestWishEditReserveAndSharedPriority(t *testing.T) {
	srv := setupWishService(t)
	ctx := context.Background()

	const (
		partnerA uint = 1
		partnerB uint = 2
		outsider uint = 3
	)

	// 1. Бронирование публичного желания
	pub, err := srv.CreateWish(ctx, wish.CreateWishParams{
		CreatedBy: partnerA,
		Title:     "Книга",
		Type:      wish.Public,
	})
	if err != nil {
		t.Fatalf("create wish: %v", err)
	}

	if _, err := srv.Reserve(ctx, pub.ID, partnerA); !errors.Is(err, wish.ErrCannotReserveOwnWish) {
		t.Fatalf("expected ErrCannotReserveOwnWish, got %v", err)
	}

	reserved, err := srv.Reserve(ctx, pub.ID, partnerB)
	if err != nil || !reserved.IsReservedBy(partnerB) {
		t.Fatalf("expected reserved by partnerB, err=%v", err)
	}

	if _, err := srv.Reserve(ctx, pub.ID, outsider); !errors.Is(err, wish.ErrAlreadyReserved) {
		t.Fatalf("expected ErrAlreadyReserved, got %v", err)
	}

	unreserved, err := srv.Unreserve(ctx, pub.ID, partnerB)
	if err != nil || unreserved.IsReserved() {
		t.Fatalf("expected unreserved, err=%v", err)
	}

	// Нельзя сделать приоритетным не-Shared желание
	if _, err := srv.TogglePriority(ctx, pub.ID, partnerA); !errors.Is(err, wish.ErrPriorityOnlyForShared) {
		t.Fatalf("expected ErrPriorityOnlyForShared, got %v", err)
	}

	// 2. Общие желания и приоритет (актуальность)
	sh1, err := srv.CreateWish(ctx, wish.CreateWishParams{
		CreatedBy: partnerA,
		Title:     "Робот-пылесос",
		Type:      wish.Shared,
	})
	if err != nil {
		t.Fatalf("create shared 1: %v", err)
	}
	sh2, err := srv.CreateWish(ctx, wish.CreateWishParams{
		CreatedBy: partnerA,
		Title:     "Кофемашина",
		Type:      wish.Shared,
	})
	if err != nil {
		t.Fatalf("create shared 2: %v", err)
	}

	// Партнёр B отмечает sh1 как актуальное — оба видят, кто отметил, и sh1 поднимается наверх списка
	prio, err := srv.TogglePriority(ctx, sh1.ID, partnerB)
	if err != nil {
		t.Fatalf("toggle priority: %v", err)
	}
	if !prio.IsPriority || prio.PriorityBy == nil || *prio.PriorityBy != partnerB {
		t.Fatalf("expected priority set by partnerB, got %+v", prio)
	}

	sharedList, err := srv.ListSharedWishes(ctx)
	if err != nil || len(sharedList) != 2 {
		t.Fatalf("list shared: len=%d err=%v", len(sharedList), err)
	}
	if sharedList[0].ID != sh1.ID || sharedList[1].ID != sh2.ID {
		t.Fatalf("expected priority wish first, got order %d, %d", sharedList[0].ID, sharedList[1].ID)
	}

	// 3. Редактирование полей и сброс приоритета при смене типа с Shared на Public
	newPrice := money.FromRubles(45000)
	edited, err := srv.UpdatePrice(ctx, sh1.ID, partnerB, &newPrice)
	if err != nil || edited.Price == nil || edited.Price.Rubles() != 45000 {
		t.Fatalf("partner should be able to edit shared wish price, got err=%v", err)
	}

	cleared, err := srv.UpdatePrice(ctx, sh1.ID, partnerA, nil)
	if err != nil || cleared.Price != nil {
		t.Fatalf("expected nil price after clear, got %+v err=%v", cleared.Price, err)
	}

	changedType, err := srv.UpdateType(ctx, sh1.ID, partnerA, wish.Public)
	if err != nil {
		t.Fatalf("update type: %v", err)
	}
	if changedType.IsPriority || changedType.PriorityBy != nil {
		t.Fatalf("expected priority cleared after changing type to Public, got %+v", changedType)
	}
}
