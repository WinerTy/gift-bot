package miniapp

import (
	"context"
	"fmt"
	"giftBot/internal/domain/saving"
	"giftBot/internal/domain/wish"
	"sync"
	"testing"
)

func TestConcurrentBotAndWebMutations(t *testing.T) {
	s := setup(t)
	ctx := context.Background()
	item, err := s.wishes.CreateWish(ctx, wish.CreateWishParams{CreatedBy: 1, Title: "Общий", Type: wish.Shared})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errors := make(chan error, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.wishes.AddPhoto(ctx, item.ID, 1, fmt.Sprintf("photo-%d", i))
			errors <- err
		}(i)
	}
	wg.Wait()
	for i := 0; i < 10; i++ {
		if err := <-errors; err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := s.wishes.GetForViewer(ctx, item.ID, 1)
	if err != nil || len(loaded.Photos()) != 10 {
		t.Fatalf("concurrent photo uploads lost data: %+v %v", loaded, err)
	}
	ids := make(chan uint, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, err := s.savings.StartSaving(ctx, saving.StartSavingParams{WishID: item.ID, ActorID: 1, TargetAmount: 10000})
			errors <- err
			if err == nil {
				ids <- m.ID
			}
		}()
	}
	wg.Wait()
	close(ids)
	for i := 0; i < 10; i++ {
		if err := <-errors; err != nil {
			t.Fatal(err)
		}
	}
	var first uint
	for id := range ids {
		if first == 0 {
			first = id
		}
		if id != first {
			t.Fatal("concurrent requests created duplicate savings")
		}
	}
}
