package wish

import (
	"giftBot/internal/domain/money"
	"slices"
	"time"

	"gorm.io/gorm"
)

type Type string

const (
	Public   Type = "public"
	Private  Type = "private"
	Shared   Type = "shared"
	Inactive Type = "inactive"
)

func (t Type) IsValid() bool {
	switch t {
	case Public, Private, Shared, Inactive:
		return true
	}
	return false
}

func ParseType(s string) (Type, error) {
	t := Type(s)
	if !t.IsValid() {
		return "", ErrInvalidType
	}
	return t, nil
}

type Model struct {
	gorm.Model
	CreatedBy     uint         `gorm:"not null;index"`
	Title         string       `gorm:"type:varchar(128);not null"`
	Description   string       `gorm:"type:varchar(2048)"`
	ExternalLinks []string     `gorm:"serializer:json"`
	PhotoFileID   string       // Старое поле оставлено для подарков с одним фото.
	PhotoFileIDs  []string     `gorm:"serializer:json"`
	Price         *money.Money `gorm:"check:price >= 0"`
	Type          Type         `gorm:"type:varchar(20);default:public;not null;index"`

	// Бронирование (только для Public желаний партнёра)
	ReservedBy *uint      `gorm:"index"`
	ReservedAt *time.Time `gorm:""`

	// Приоритет / актуальность (только для Shared желаний, видно обоим партнёрам)
	IsPriority bool  `gorm:"not null;default:false;index"`
	PriorityBy *uint `gorm:""`
}

func (Model) TableName() string {
	return "wishes"
}

func (w *Model) Photos() []string {
	if len(w.PhotoFileIDs) > 0 {
		return slices.Clone(w.PhotoFileIDs)
	}
	if w.PhotoFileID != "" {
		return []string{w.PhotoFileID}
	}
	return nil
}

func (w *Model) IsReserved() bool {
	return w.ReservedBy != nil
}

func (w *Model) IsReservedBy(profileID uint) bool {
	return w.ReservedBy != nil && *w.ReservedBy == profileID
}

func (w *Model) BeforeSave(tx *gorm.DB) error {
	if !w.Type.IsValid() {
		return ErrInvalidType
	}
	if w.Price != nil && *w.Price < 0 {
		return ErrNegativePrice
	}
	// Приоритет допустим только для общих желаний
	if w.Type != Shared {
		w.IsPriority = false
		w.PriorityBy = nil
	}
	// Бронирование имеет смысл только для публичных личных желаний
	if w.Type != Public {
		w.ReservedBy = nil
		w.ReservedAt = nil
	}
	return nil
}
