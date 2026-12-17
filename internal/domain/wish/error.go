package wish

import "errors"

var (
	ErrEmptyTitle            = errors.New("wish title cannot be empty")
	ErrTitleTooLong          = errors.New("wish title exceeds 128 characters")
	ErrDescriptionTooLong    = errors.New("wish description exceeds 2048 characters")
	ErrInvalidType           = errors.New("wish type is not valid")
	ErrNegativePrice         = errors.New("wish price cannot be negative")
	ErrInvalidLink           = errors.New("external link must be a valid http/https URL")
	ErrInvalidPhoto          = errors.New("photo file ID cannot be empty")
	ErrTooManyPhotos         = errors.New("wish cannot have more than 10 photos")
	ErrWishNotFound          = errors.New("wish not found")
	ErrAccessDenied          = errors.New("access to wish denied")
	ErrCannotReserveOwnWish  = errors.New("cannot reserve own wish")
	ErrReserveOnlyPublic     = errors.New("only public wishes can be reserved")
	ErrAlreadyReserved       = errors.New("wish is already reserved by another user")
	ErrNotReserved           = errors.New("wish is not reserved")
	ErrNotReservedByYou      = errors.New("wish is reserved by another user")
	ErrPriorityOnlyForShared = errors.New("only shared wishes can be marked as priority")
)
