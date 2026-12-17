package profile

import "errors"

var (
	ErrNotValidGender       = errors.New("gender not valid")
	ErrIDNotAllowed         = errors.New("id not allowed")
	ErrProfileAlreadyExists = errors.New("profile already exists")
)
