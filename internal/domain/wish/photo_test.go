package wish_test

import (
	"context"
	"errors"
	"fmt"
	"giftBot/internal/domain/wish"
	"giftBot/internal/persistence/sqlite"
	"slices"
	"testing"

	glebarez "github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func TestWishPhotoLifecycle(t *testing.T) {
	srv := setupWishService(t)
	ctx := context.Background()
	item, err := srv.CreateWish(ctx, wish.CreateWishParams{
		CreatedBy: 1, Title: "Фотоаппарат", Type: wish.Public,
		PhotoFileIDs: []string{"telegram-photo-1", "telegram-photo-2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := srv.GetForViewer(ctx, item.ID, 2)
	if err != nil || !slices.Equal(loaded.Photos(), []string{"telegram-photo-1", "telegram-photo-2"}) {
		t.Fatalf("photos were not persisted: item=%+v err=%v", loaded, err)
	}
	if _, err := srv.AddPhoto(ctx, item.ID, 2, "other-photo"); !errors.Is(err, wish.ErrAccessDenied) {
		t.Fatalf("partner edited personal photos: %v", err)
	}
	if _, err := srv.UpdatePhotos(ctx, item.ID, 2, nil); !errors.Is(err, wish.ErrAccessDenied) {
		t.Fatalf("partner cleared personal photos: %v", err)
	}
	if _, err := srv.AddPhoto(ctx, item.ID, 1, "telegram-photo-3"); err != nil {
		t.Fatal(err)
	}
	loaded, err = srv.GetForViewer(ctx, item.ID, 1)
	if err != nil || !slices.Equal(loaded.Photos(), []string{"telegram-photo-1", "telegram-photo-2", "telegram-photo-3"}) {
		t.Fatalf("append lost existing photos: item=%+v err=%v", loaded, err)
	}
	for _, photos := range [][]string{{"replacement-1", "replacement-2"}, nil} {
		if _, err := srv.UpdatePhotos(ctx, item.ID, 1, photos); err != nil {
			t.Fatal(err)
		}
		loaded, err := srv.GetForViewer(ctx, item.ID, 1)
		if err != nil || !slices.Equal(loaded.Photos(), photos) {
			t.Fatalf("photos update/clear not persisted: item=%+v err=%v", loaded, err)
		}
	}

	if _, err := srv.UpdateType(ctx, item.ID, 1, wish.Shared); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.AddPhoto(ctx, item.ID, 2, "shared-photo"); err != nil {
		t.Fatalf("partner cannot edit shared photos: %v", err)
	}
	if _, err := srv.UpdateType(ctx, item.ID, 1, wish.Private); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.GetForViewer(ctx, item.ID, 2); !errors.Is(err, wish.ErrAccessDenied) {
		t.Fatalf("private photos are accessible to partner: %v", err)
	}
	if err := srv.Archive(ctx, item.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.AddPhoto(ctx, item.ID, 1, "archived-photo"); !errors.Is(err, wish.ErrWishNotFound) {
		t.Fatalf("archived photos can be edited: %v", err)
	}
	if _, err := srv.UpdatePhotos(ctx, 999, 1, nil); !errors.Is(err, wish.ErrWishNotFound) {
		t.Fatalf("expected missing wish error, got %v", err)
	}
}

func TestWishPhotosValidateLimitAndDuplicates(t *testing.T) {
	srv := setupWishService(t)
	ctx := context.Background()
	photos := make([]string, wish.MaxPhotos)
	for i := range photos {
		photos[i] = fmt.Sprintf("photo-%d", i)
	}
	for _, tc := range []struct {
		photos []string
		want   error
	}{
		{[]string{" "}, wish.ErrInvalidPhoto},
		{append(slices.Clone(photos), "extra"), wish.ErrTooManyPhotos},
	} {
		if _, err := srv.CreateWish(ctx, wish.CreateWishParams{CreatedBy: 1, Title: "Книга", PhotoFileIDs: tc.photos}); !errors.Is(err, tc.want) {
			t.Fatalf("create validation: got %v, want %v", err, tc.want)
		}
	}
	item, err := srv.CreateWish(ctx, wish.CreateWishParams{CreatedBy: 1, Title: "Книга", PhotoFileIDs: photos})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.AddPhoto(ctx, item.ID, 1, photos[0]); err != nil {
		t.Fatalf("duplicate consumed a photo slot: %v", err)
	}
	if _, err := srv.AddPhoto(ctx, item.ID, 1, "extra"); !errors.Is(err, wish.ErrTooManyPhotos) {
		t.Fatalf("expected photo limit, got %v", err)
	}
	if _, err := srv.AddPhoto(ctx, item.ID, 1, ""); !errors.Is(err, wish.ErrInvalidPhoto) {
		t.Fatalf("expected invalid photo, got %v", err)
	}
	if _, err := srv.UpdatePhotos(ctx, item.ID, 1, append(slices.Clone(photos), "extra")); !errors.Is(err, wish.ErrTooManyPhotos) {
		t.Fatalf("update bypassed photo limit: %v", err)
	}
	loaded, err := srv.GetForViewer(ctx, item.ID, 1)
	if err != nil || !slices.Equal(loaded.Photos(), photos) {
		t.Fatalf("rejected photo damaged saved photos: item=%+v err=%v", loaded, err)
	}
	updated, err := srv.UpdatePhotos(ctx, item.ID, 1, []string{" photo ", "photo", "second"})
	if err != nil || !slices.Equal(updated.Photos(), []string{"photo", "second"}) {
		t.Fatalf("normalization failed: item=%+v err=%v", updated, err)
	}
}

func TestWishPhotoMigrationPreservesExistingWishes(t *testing.T) {
	for _, legacyPhoto := range []string{"", "legacy-photo"} {
		t.Run("legacy="+legacyPhoto, func(t *testing.T) {
			db, err := gorm.Open(glebarez.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = sqlDB.Close() })
			if _, err := sqlDB.Exec(`CREATE TABLE wishes (
				id integer PRIMARY KEY, created_by integer NOT NULL,
				title text NOT NULL, type text NOT NULL DEFAULT 'public', photo_file_id text
			)`); err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.Exec(`INSERT INTO wishes (id, created_by, title, type, photo_file_id) VALUES (1, 1, 'Книга', 'public', ?)`, legacyPhoto); err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(&wish.Model{}); err != nil {
				t.Fatal(err)
			}
			srv := wish.NewService(sqlite.NewWishRepository(db, zap.NewNop()), zap.NewNop())
			ctx := context.Background()
			item, err := srv.GetForViewer(ctx, 1, 1)
			var want []string
			if legacyPhoto != "" {
				want = []string{legacyPhoto}
			}
			if err != nil || item.Title != "Книга" || !slices.Equal(item.Photos(), want) {
				t.Fatalf("legacy wish changed after migration: item=%+v err=%v", item, err)
			}
			if _, err := srv.AddPhoto(ctx, 1, 1, "new-photo"); err != nil {
				t.Fatalf("cannot append after migration: %v", err)
			}
			item, err = srv.GetForViewer(ctx, 1, 1)
			if err != nil || !slices.Equal(item.Photos(), append(want, "new-photo")) || item.PhotoFileID != "" {
				t.Fatalf("legacy photo lost or not moved to collection: item=%+v err=%v", item, err)
			}
			if _, err := srv.UpdatePhotos(ctx, 1, 1, nil); err != nil {
				t.Fatal(err)
			}
			item, err = srv.GetForViewer(ctx, 1, 1)
			if err != nil || len(item.Photos()) != 0 {
				t.Fatalf("cleared legacy photo reappeared: item=%+v err=%v", item, err)
			}
		})
	}
}
