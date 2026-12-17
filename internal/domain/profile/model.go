package profile

import "gorm.io/gorm"

type Gender string

var (
	GenderMale    Gender = "male"
	GenderFemale  Gender = "female"
	GenderUnknown Gender = "unknown"
)

func (g Gender) IsValid() bool {
	switch g {
	case GenderMale, GenderFemale, GenderUnknown:
		return true
	}
	return false
}

// ParseGender преобразует внешнюю строку в Gender
func ParseGender(s string) (Gender, error) {
	g := Gender(s)
	if !g.IsValid() {
		return "", ErrNotValidGender
	}
	return g, nil
}

type Model struct {
	gorm.Model
	TelegramID int64  `gorm:"not null;uniqueIndex"`
	Name       string `gorm:"type:varchar(128);not null"`
	Gender     Gender `gorm:"type:varchar(10);default:unknown;not null"`
}

func (Model) TableName() string {
	return "profiles"
}

func (u *Model) BeforeSave(tx *gorm.DB) error {
	if !u.Gender.IsValid() {
		return ErrNotValidGender
	}
	return nil
}
