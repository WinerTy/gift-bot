package profile

import (
	"context"
	"slices"

	"go.uber.org/zap"
)

type Service struct {
	repo       Repository
	logger     *zap.Logger
	allowedIds []int64
}

func NewService(repo Repository, allowedIds []int64, logger *zap.Logger) *Service {
	return &Service{repo: repo, logger: logger, allowedIds: allowedIds}
}

type CreateProfileParams struct {
	Name       string
	TelegramID int64
	Gender     string
}

func (s *Service) CreateProfile(ctx context.Context, params CreateProfileParams) (*Model, error) {
	if err := s.validateTelegramId(params.TelegramID); err != nil {
		return nil, err
	}

	usr, err := s.repo.GetByTelegramID(ctx, params.TelegramID)
	if err != nil {
		return nil, err
	}
	if usr != nil {
		return nil, ErrProfileAlreadyExists
	}

	gender := GenderUnknown
	if params.Gender != "" {
		parsed, err := ParseGender(params.Gender)
		if err != nil {
			return nil, err
		}
		gender = parsed
	}

	obj := &Model{
		Name:       params.Name,
		TelegramID: params.TelegramID,
		Gender:     gender,
	}
	if err := s.repo.Create(ctx, obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func (s *Service) GetByID(ctx context.Context, id uint) (*Model, error) {
	return s.repo.GetByID(ctx, id)
}

func (s *Service) GetByTelegramID(ctx context.Context, telegramID int64) (*Model, error) {
	if err := s.validateTelegramId(telegramID); err != nil {
		return nil, err
	}
	return s.repo.GetByTelegramID(ctx, telegramID)
}

func (s *Service) IsAllowed(telegramID int64) bool {
	return slices.Contains(s.allowedIds, telegramID)
}

func (s *Service) validateTelegramId(id int64) error {
	if s.IsAllowed(id) {
		return nil
	}
	return ErrIDNotAllowed
}
