package money

import "fmt"

type Money int64

const kopecksPerRuble = 100

func FromRubles(rub int64) Money {
	return Money(rub * kopecksPerRuble)
}

// Rubles возвращает целые рубли
func (m Money) Rubles() int64 {
	return int64(m) / kopecksPerRuble
}

func (m Money) String() string {
	rub := int64(m) / kopecksPerRuble
	kop := int64(m) % kopecksPerRuble
	if kop < 0 {
		kop = -kop
	}
	if kop == 0 {
		return fmt.Sprintf("%d ₽", rub)
	}
	return fmt.Sprintf("%d.%02d ₽", rub, kop)
}
