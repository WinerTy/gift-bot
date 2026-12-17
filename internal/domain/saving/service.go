package saving

import (
	"context"
	"giftBot/internal/domain/money"
	"giftBot/internal/domain/wish"
	"sync"

	"go.uber.org/zap"
)

// WishProvider описывает операции домена желаний, необходимые сервису накоплений.
type WishProvider interface {
	GetForViewer(ctx context.Context, wishID uint, viewerProfileID uint) (*wish.Model, error)
	Reserve(ctx context.Context, wishID uint, actorID uint) (*wish.Model, error)
}

type Service struct {
	mu     sync.Mutex // Serialize bot/web mutations, including the active-saving check and creation.
	repo   Repository
	wishes WishProvider
	logger *zap.Logger
}

func NewService(repo Repository, wishes WishProvider, logger *zap.Logger) *Service {
	return &Service{
		repo:   repo,
		wishes: wishes,
		logger: logger,
	}
}

type StartSavingParams struct {
	WishID       uint
	ActorID      uint
	TargetAmount money.Money // если <= 0, берётся из Wish.Price
}

// StartSaving создаёт (или возвращает уже активную) копилку для желания.
// Для Public-желания создаётся личная скрытая от автора копилка (и желание бронируется за партнёром).
// Для Shared-желания создаётся единая общая копилка, пополнять которую могут оба партнёра.
func (s *Service) StartSaving(ctx context.Context, params StartSavingParams) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := s.wishes.GetForViewer(ctx, params.WishID, params.ActorID)
	if err != nil {
		return nil, err
	}

	target := params.TargetAmount
	if target <= 0 && w.Price != nil && *w.Price > 0 {
		target = *w.Price
	}

	switch w.Type {
	case wish.Public:
		if w.CreatedBy == params.ActorID {
			return nil, ErrCannotSaveOwnPublicWish
		}
		if w.ReservedBy != nil && *w.ReservedBy != params.ActorID {
			return nil, ErrWishReservedByOther
		}

		existing, err := s.repo.GetCurrentPersonal(ctx, w.ID, params.ActorID)
		if err != nil {
			return nil, err
		}
		if existing != nil && existing.Status == StatusActive {
			return existing, nil
		}

		if target <= 0 {
			return nil, ErrInvalidTargetAmount
		}

		// Автоматически бронируем подарок за копящим партнёром
		if w.ReservedBy == nil {
			if _, err := s.wishes.Reserve(ctx, w.ID, params.ActorID); err != nil {
				return nil, err
			}
		}

		ownerID := params.ActorID
		obj := &Model{
			WishID:       w.ID,
			IsShared:     false,
			OwnerID:      &ownerID,
			TargetAmount: target,
			SavedAmount:  0,
			Status:       StatusActive,
		}
		if err := s.repo.Create(ctx, obj); err != nil {
			return nil, err
		}
		return obj, nil

	case wish.Shared:
		existing, err := s.repo.GetCurrentShared(ctx, w.ID)
		if err != nil {
			return nil, err
		}
		if existing != nil && existing.Status == StatusActive {
			return existing, nil
		}

		if target <= 0 {
			return nil, ErrInvalidTargetAmount
		}

		obj := &Model{
			WishID:       w.ID,
			IsShared:     true,
			OwnerID:      nil,
			TargetAmount: target,
			SavedAmount:  0,
			Status:       StatusActive,
		}
		if err := s.repo.Create(ctx, obj); err != nil {
			return nil, err
		}
		return obj, nil

	default:
		return nil, ErrCannotSavePrivateWish
	}
}

// GetForWish возвращает текущую копилку (и вклады участников) по желанию, если она доступна viewerID.
func (s *Service) GetForWish(ctx context.Context, w *wish.Model, viewerID uint) (*Model, []Contribution, error) {
	if w == nil {
		return nil, nil, nil
	}

	var (
		sav *Model
		err error
	)
	switch w.Type {
	case wish.Shared:
		sav, err = s.repo.GetCurrentShared(ctx, w.ID)
	case wish.Public:
		// Автор Public-желания не должен видеть чужую копилку (сюрприз)
		if w.CreatedBy == viewerID {
			return nil, nil, nil
		}
		sav, err = s.repo.GetCurrentPersonal(ctx, w.ID, viewerID)
	default:
		return nil, nil, nil
	}
	if err != nil || sav == nil {
		return nil, nil, err
	}

	contribs, err := s.repo.ListContributions(ctx, sav.ID)
	if err != nil {
		return sav, nil, err
	}
	return sav, contribs, nil
}

func (s *Service) GetByID(ctx context.Context, savingID uint, viewerID uint) (*Model, []Contribution, error) {
	sav, err := s.repo.GetByID(ctx, savingID)
	if err != nil {
		return nil, nil, err
	}
	if sav == nil || sav.Status == StatusCancelled {
		return nil, nil, ErrSavingNotFound
	}
	if !sav.CanAccess(viewerID) {
		return nil, nil, ErrSavingAccessDenied
	}

	contribs, err := s.repo.ListContributions(ctx, sav.ID)
	if err != nil {
		return sav, nil, err
	}
	return sav, contribs, nil
}

func (s *Service) ListActiveForUser(ctx context.Context, viewerID uint) ([]Model, error) {
	return s.repo.ListActiveForProfile(ctx, viewerID)
}

func (s *Service) Deposit(ctx context.Context, savingID uint, actorID uint, amount money.Money) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if amount <= 0 {
		return nil, ErrInvalidAmount
	}
	if _, err := s.loadEditable(ctx, savingID, actorID); err != nil {
		return nil, err
	}
	return s.repo.ApplyDelta(ctx, savingID, actorID, amount)
}

func (s *Service) Withdraw(ctx context.Context, savingID uint, actorID uint, amount money.Money) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if amount <= 0 {
		return nil, ErrInvalidAmount
	}
	if _, err := s.loadEditable(ctx, savingID, actorID); err != nil {
		return nil, err
	}
	return s.repo.ApplyDelta(ctx, savingID, actorID, -amount)
}

func (s *Service) UpdateTarget(ctx context.Context, savingID uint, actorID uint, newTarget money.Money) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if newTarget <= 0 {
		return nil, ErrInvalidTargetAmount
	}
	sav, err := s.loadEditable(ctx, savingID, actorID)
	if err != nil {
		return nil, err
	}
	sav.TargetAmount = newTarget
	if err := s.repo.Update(ctx, sav); err != nil {
		return nil, err
	}
	return sav, nil
}

func (s *Service) Complete(ctx context.Context, savingID uint, actorID uint) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sav, err := s.loadEditable(ctx, savingID, actorID)
	if err != nil {
		return nil, err
	}
	sav.Status = StatusCompleted
	if err := s.repo.Update(ctx, sav); err != nil {
		return nil, err
	}
	return sav, nil
}

func (s *Service) Cancel(ctx context.Context, savingID uint, actorID uint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sav, err := s.loadEditable(ctx, savingID, actorID)
	if err != nil {
		return err
	}
	sav.Status = StatusCancelled
	return s.repo.Update(ctx, sav)
}

func (s *Service) loadEditable(ctx context.Context, savingID uint, actorID uint) (*Model, error) {
	sav, err := s.repo.GetByID(ctx, savingID)
	if err != nil {
		return nil, err
	}
	if sav == nil || sav.Status == StatusCancelled {
		return nil, ErrSavingNotFound
	}
	if !sav.CanAccess(actorID) {
		return nil, ErrSavingAccessDenied
	}
	if sav.Status != StatusActive {
		return nil, ErrSavingNotActive
	}
	return sav, nil
}
