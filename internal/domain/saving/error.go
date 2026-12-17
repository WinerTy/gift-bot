package saving

import "errors"

var (
	ErrInvalidTargetAmount     = errors.New("saving target amount must be positive")
	ErrInvalidAmount           = errors.New("transaction amount must be positive")
	ErrSavingNotFound          = errors.New("saving not found")
	ErrSavingNotActive         = errors.New("saving is not active")
	ErrSavingAccessDenied      = errors.New("access to saving denied")
	ErrCannotSaveOwnPublicWish = errors.New("cannot save for own public wish; make it shared instead")
	ErrCannotSavePrivateWish   = errors.New("cannot save for private or inactive wish")
	ErrWishReservedByOther     = errors.New("wish is reserved by another user")
)
