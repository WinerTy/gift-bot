package wish

import (
	"context"
	"giftBot/internal/domain/money"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"
)

const (
	MaxPhotos         = 10
	MaxTitleLen       = 128
	MaxDescriptionLen = 2048
)

type Service struct {
	mu     sync.Mutex // Bot and Mini App share this service; serialize read-modify-write operations.
	repo   Repository
	logger *zap.Logger
}

func NewService(repo Repository, logger *zap.Logger) *Service {
	return &Service{repo: repo, logger: logger}
}

type CreateWishParams struct {
	CreatedBy     uint
	Title         string
	Description   string
	ExternalLinks []string
	PhotoFileIDs  []string
	Price         *money.Money
	Type          Type
}

func (s *Service) CreateWish(ctx context.Context, params CreateWishParams) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := validatedWish(params)
	if err != nil {
		return nil, err
	}
	if err := s.repo.Create(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func validatedWish(params CreateWishParams) (*Model, error) {
	title, err := validateTitle(params.Title)
	if err != nil {
		return nil, err
	}

	desc, err := validateDescription(params.Description)
	if err != nil {
		return nil, err
	}

	if params.Price != nil && *params.Price < 0 {
		return nil, ErrNegativePrice
	}

	wishType := params.Type
	if wishType == "" {
		wishType = Public
	}
	if !wishType.IsValid() || wishType == Inactive {
		return nil, ErrInvalidType
	}

	links, err := normalizeLinks(params.ExternalLinks)
	if err != nil {
		return nil, err
	}

	photos, err := normalizePhotos(params.PhotoFileIDs)
	if err != nil {
		return nil, err
	}

	obj := &Model{
		CreatedBy:     params.CreatedBy,
		Title:         title,
		Description:   desc,
		ExternalLinks: links,
		PhotoFileIDs:  photos,
		Price:         params.Price,
		Type:          wishType,
	}

	return obj, nil
}

// UpdateDetails validates the whole form before a single write; photos are managed separately.
func (s *Service) UpdateDetails(ctx context.Context, id, actorID uint, params CreateWishParams) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := s.loadEditable(ctx, id, actorID)
	if err != nil {
		return nil, err
	}
	if obj.CreatedBy != actorID && params.Type != obj.Type {
		return nil, ErrAccessDenied
	}
	params.CreatedBy = obj.CreatedBy
	params.PhotoFileIDs = obj.Photos()
	next, err := validatedWish(params)
	if err != nil {
		return nil, err
	}
	obj.Title, obj.Description, obj.Price, obj.ExternalLinks = next.Title, next.Description, next.Price, next.ExternalLinks
	if obj.Type != next.Type {
		obj.Type = next.Type
		if obj.Type != Shared {
			obj.IsPriority = false
			obj.PriorityBy = nil
		}
		if obj.Type != Public {
			obj.ReservedBy = nil
			obj.ReservedAt = nil
		}
	}
	if err := s.repo.Update(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

// GetForViewer возвращает желание, проверяя права доступа текущего профиля.
func (s *Service) GetForViewer(ctx context.Context, wishID uint, viewerProfileID uint) (*Model, error) {
	obj, err := s.repo.GetByID(ctx, wishID)
	if err != nil {
		return nil, err
	}
	if obj == nil || obj.Type == Inactive {
		return nil, ErrWishNotFound
	}
	// Чужое желание доступно только если оно Public или Shared
	if obj.CreatedBy != viewerProfileID && obj.Type != Public && obj.Type != Shared {
		return nil, ErrAccessDenied
	}
	return obj, nil
}

func (s *Service) GetByIDs(ctx context.Context, ids []uint) (map[uint]Model, error) {
	res := make(map[uint]Model, len(ids))
	if len(ids) == 0 {
		return res, nil
	}
	items, err := s.repo.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		res[it.ID] = it
	}
	return res, nil
}

// CanEdit проверяет, имеет ли профиль право редактировать поля желания.
// Автор может редактировать любое своё желание; общее (Shared) желание могут редактировать оба партнёра,
// кроме перевода в Private/удаления (это доступно только автору).
func CanEdit(w *Model, actorProfileID uint) bool {
	if w == nil || w.Type == Inactive {
		return false
	}
	return w.CreatedBy == actorProfileID || w.Type == Shared
}

func (s *Service) UpdateTitle(ctx context.Context, wishID uint, actorID uint, newTitle string) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := s.loadEditable(ctx, wishID, actorID)
	if err != nil {
		return nil, err
	}
	title, err := validateTitle(newTitle)
	if err != nil {
		return nil, err
	}
	obj.Title = title
	if err := s.repo.Update(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func (s *Service) UpdateDescription(ctx context.Context, wishID uint, actorID uint, newDesc string) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := s.loadEditable(ctx, wishID, actorID)
	if err != nil {
		return nil, err
	}
	desc, err := validateDescription(newDesc)
	if err != nil {
		return nil, err
	}
	obj.Description = desc
	if err := s.repo.Update(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func (s *Service) UpdatePrice(ctx context.Context, wishID uint, actorID uint, newPrice *money.Money) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := s.loadEditable(ctx, wishID, actorID)
	if err != nil {
		return nil, err
	}
	if newPrice != nil && *newPrice < 0 {
		return nil, ErrNegativePrice
	}
	obj.Price = newPrice
	if err := s.repo.Update(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func (s *Service) UpdateLinks(ctx context.Context, wishID uint, actorID uint, rawLinks []string) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := s.loadEditable(ctx, wishID, actorID)
	if err != nil {
		return nil, err
	}
	links, err := normalizeLinks(rawLinks)
	if err != nil {
		return nil, err
	}
	obj.ExternalLinks = links
	if err := s.repo.Update(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func (s *Service) AddPhoto(ctx context.Context, wishID uint, actorID uint, fileID string) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := s.loadEditable(ctx, wishID, actorID)
	if err != nil {
		return nil, err
	}
	photos, err := normalizePhotos(append(obj.Photos(), fileID))
	if err != nil {
		return nil, err
	}
	obj.PhotoFileIDs = photos
	obj.PhotoFileID = ""
	if err := s.repo.Update(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func (s *Service) UpdatePhotos(ctx context.Context, wishID uint, actorID uint, fileIDs []string) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := s.loadEditable(ctx, wishID, actorID)
	if err != nil {
		return nil, err
	}
	photos, err := normalizePhotos(fileIDs)
	if err != nil {
		return nil, err
	}
	obj.PhotoFileIDs = photos
	obj.PhotoFileID = ""
	if err := s.repo.Update(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func normalizePhotos(fileIDs []string) ([]string, error) {
	var photos []string
	for _, fileID := range fileIDs {
		fileID = strings.TrimSpace(fileID)
		if fileID == "" {
			return nil, ErrInvalidPhoto
		}
		if !slices.Contains(photos, fileID) {
			photos = append(photos, fileID)
		}
		if len(photos) > MaxPhotos {
			return nil, ErrTooManyPhotos
		}
	}
	return photos, nil
}

// UpdateType меняет тип видимости желания (доступно только автору желания).
func (s *Service) UpdateType(ctx context.Context, wishID uint, actorID uint, newType Type) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := s.repo.GetByID(ctx, wishID)
	if err != nil {
		return nil, err
	}
	if obj == nil || obj.Type == Inactive {
		return nil, ErrWishNotFound
	}
	if obj.CreatedBy != actorID {
		return nil, ErrAccessDenied
	}
	if !newType.IsValid() || newType == Inactive {
		return nil, ErrInvalidType
	}
	obj.Type = newType
	if newType != Shared {
		obj.IsPriority = false
		obj.PriorityBy = nil
	}
	if newType != Public {
		obj.ReservedBy = nil
		obj.ReservedAt = nil
	}
	if err := s.repo.Update(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

// Archive переводит желание в Inactive (доступно только автору).
func (s *Service) Archive(ctx context.Context, wishID uint, actorID uint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := s.repo.GetByID(ctx, wishID)
	if err != nil {
		return err
	}
	if obj == nil || obj.Type == Inactive {
		return ErrWishNotFound
	}
	if obj.CreatedBy != actorID {
		return ErrAccessDenied
	}
	obj.Type = Inactive
	obj.IsPriority = false
	obj.PriorityBy = nil
	obj.ReservedBy = nil
	obj.ReservedAt = nil
	return s.repo.Update(ctx, obj)
}

// Reserve бронирует публичное желание партнёра за текущим пользователем.
func (s *Service) Reserve(ctx context.Context, wishID uint, actorID uint) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := s.repo.GetByID(ctx, wishID)
	if err != nil {
		return nil, err
	}
	if obj == nil || obj.Type == Inactive {
		return nil, ErrWishNotFound
	}
	if obj.Type != Public {
		return nil, ErrReserveOnlyPublic
	}
	if obj.CreatedBy == actorID {
		return nil, ErrCannotReserveOwnWish
	}
	if obj.ReservedBy != nil {
		if *obj.ReservedBy == actorID {
			return obj, nil
		}
		return nil, ErrAlreadyReserved
	}

	now := time.Now()
	obj.ReservedBy = &actorID
	obj.ReservedAt = &now
	if err := s.repo.Update(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

// Unreserve снимает бронь с публичного желания.
func (s *Service) Unreserve(ctx context.Context, wishID uint, actorID uint) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := s.repo.GetByID(ctx, wishID)
	if err != nil {
		return nil, err
	}
	if obj == nil || obj.Type == Inactive {
		return nil, ErrWishNotFound
	}
	if obj.ReservedBy == nil {
		return nil, ErrNotReserved
	}
	if *obj.ReservedBy != actorID {
		return nil, ErrNotReservedByYou
	}

	obj.ReservedBy = nil
	obj.ReservedAt = nil
	if err := s.repo.Update(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

// TogglePriority переключает статус актуальности/приоритета для общего (Shared) желания.
// Вызывать может любой из партнёров; имя отметившего сохраняется в PriorityBy.
func (s *Service) TogglePriority(ctx context.Context, wishID uint, actorID uint) (*Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, err := s.repo.GetByID(ctx, wishID)
	if err != nil {
		return nil, err
	}
	if obj == nil || obj.Type == Inactive {
		return nil, ErrWishNotFound
	}
	if obj.Type != Shared {
		return nil, ErrPriorityOnlyForShared
	}

	if obj.IsPriority {
		obj.IsPriority = false
		obj.PriorityBy = nil
	} else {
		obj.IsPriority = true
		obj.PriorityBy = &actorID
	}

	if err := s.repo.Update(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

// ListMyWishes возвращает активные желания пользователя.
func (s *Service) ListMyWishes(ctx context.Context, profileID uint) ([]Model, error) {
	return s.repo.ListByCreator(ctx, profileID)
}

// ListPartnerWishes возвращает публичные личные желания партнёра.
func (s *Service) ListPartnerWishes(ctx context.Context, viewerProfileID uint) ([]Model, error) {
	return s.repo.ListPublicExcludingCreator(ctx, viewerProfileID)
}

// ListSharedWishes возвращает все общие (Shared) желания (приоритетные идут первыми).
func (s *Service) ListSharedWishes(ctx context.Context) ([]Model, error) {
	return s.repo.ListShared(ctx)
}

func (s *Service) loadEditable(ctx context.Context, wishID uint, actorID uint) (*Model, error) {
	obj, err := s.repo.GetByID(ctx, wishID)
	if err != nil {
		return nil, err
	}
	if obj == nil || obj.Type == Inactive {
		return nil, ErrWishNotFound
	}
	if !CanEdit(obj, actorID) {
		return nil, ErrAccessDenied
	}
	return obj, nil
}

func validateTitle(raw string) (string, error) {
	title := strings.TrimSpace(raw)
	if title == "" {
		return "", ErrEmptyTitle
	}
	if utf8.RuneCountInString(title) > MaxTitleLen {
		return "", ErrTitleTooLong
	}
	return title, nil
}

func validateDescription(raw string) (string, error) {
	desc := strings.TrimSpace(raw)
	if utf8.RuneCountInString(desc) > MaxDescriptionLen {
		return "", ErrDescriptionTooLong
	}
	return desc, nil
}

func normalizeLinks(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	res := make([]string, 0, len(raw))
	for _, item := range raw {
		link := strings.TrimSpace(item)
		if link == "" {
			continue
		}
		if err := ValidateLink(link); err != nil {
			return nil, err
		}
		res = append(res, link)
	}
	return res, nil
}

// ValidateLink проверяет, что строка является корректным http/https URL.
func ValidateLink(raw string) error {
	u, err := url.ParseRequestURI(strings.TrimSpace(raw))
	if err != nil {
		return ErrInvalidLink
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ErrInvalidLink
	}
	return nil
}
