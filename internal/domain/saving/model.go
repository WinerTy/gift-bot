package saving

import (
	"giftBot/internal/domain/money"

	"gorm.io/gorm"
)

type Status string

const (
	StatusActive    Status = "active"
	StatusCompleted Status = "completed"
	StatusCancelled Status = "cancelled"
)

// Model — корень агрегата накоплений (личная копилка на подарок партнёра или общая копилка на Shared-желание).
type Model struct {
	gorm.Model
	WishID       uint        `gorm:"not null;index"`
	IsShared     bool        `gorm:"not null;default:false;index"`
	OwnerID      *uint       `gorm:"index"` // заполняется для личной копилки; nil для общей (Shared)
	TargetAmount money.Money `gorm:"not null;check:target_amount > 0"`
	SavedAmount  money.Money `gorm:"not null;default:0;check:saved_amount >= 0"`
	Status       Status      `gorm:"type:varchar(20);default:active;not null;index"`
}

func (Model) TableName() string {
	return "wish_savings"
}

// Entry — дочерняя сущность агрегата: запись о пополнении или списании, чтобы знать вклад каждого партнёра.
type Entry struct {
	gorm.Model
	SavingID  uint        `gorm:"not null;index"`
	ProfileID uint        `gorm:"not null;index"`
	Amount    money.Money `gorm:"not null"` // >0 пополнение, <0 списание
}

func (Entry) TableName() string {
	return "wish_saving_entries"
}

// Contribution отражает суммарный вклад конкретного профиля в копилку.
type Contribution struct {
	ProfileID uint
	Amount    money.Money
}

// CanAccess проверяет, имеет ли пользователь доступ к просмотру и управлению копилкой.
func (m *Model) CanAccess(profileID uint) bool {
	if m == nil {
		return false
	}
	if m.IsShared {
		return true
	}
	return m.OwnerID != nil && *m.OwnerID == profileID
}

// Remaining возвращает оставшуюся до цели сумму.
func (m *Model) Remaining() money.Money {
	if m.SavedAmount >= m.TargetAmount {
		return 0
	}
	return m.TargetAmount - m.SavedAmount
}

// ProgressPercent возвращает процент выполнения цели (0..100).
func (m *Model) ProgressPercent() int {
	if m.TargetAmount <= 0 {
		return 0
	}
	p := int(int64(m.SavedAmount) * 100 / int64(m.TargetAmount))
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

// IsGoalReached показывает, набрана ли целевая сумма.
func (m *Model) IsGoalReached() bool {
	return m.TargetAmount > 0 && m.SavedAmount >= m.TargetAmount
}
