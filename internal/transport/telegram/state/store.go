package state

import "sync"

// Step обозначает текущий шаг многошагового диалога с пользователем.
type Step string

// Entry хранит активный шаг и промежуточные данные диалога.
type Entry struct {
	Step Step
	Data any
}

// Store — потокобезопасное in-memory хранилище состояний диалогов по Telegram user ID.
type Store struct {
	mu    sync.RWMutex
	items map[int64]Entry
}

func NewStore() *Store {
	return &Store{
		items: make(map[int64]Entry),
	}
}

func (s *Store) Set(userID int64, step Step, data any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[userID] = Entry{
		Step: step,
		Data: data,
	}
}

func (s *Store) Get(userID int64) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.items[userID]
	return entry, ok
}

func (s *Store) Clear(userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, userID)
}
