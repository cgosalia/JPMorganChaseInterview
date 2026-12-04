// Package store owns the in-memory indexes and their synchronization.
package store

import (
	"order-management/internal/model"
	"order-management/internal/store/avl"
	"sync"
)

type orderBook struct{ buy, sell avl.Tree }

func (b *orderBook) tree(side model.Side) *avl.Tree {
	if side == model.Buy {
		return &b.buy
	}
	return &b.sell
}

// Store uses a single RWMutex to make changes to both indexes atomic and to
// allow concurrent coherent pricing reads. Zero value is not usable; use New.
type Store struct {
	mu      sync.RWMutex
	orders  map[int64]model.Order
	books   map[string]*orderBook
	deleted map[int64]struct{} // retain IDs for the lifetime of the process
}

func New() *Store {
	return &Store{orders: make(map[int64]model.Order), books: make(map[string]*orderBook), deleted: make(map[int64]struct{})}
}

func (s *Store) Add(o model.Order) error {
	if o.Symbol == "" || !o.Side.Valid() || o.Amount <= 0 || o.Price <= 0 {
		return model.ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.orders[o.ID]; exists {
		return model.ErrOrderExists
	}
	if _, exists := s.deleted[o.ID]; exists {
		return model.ErrOrderExists
	}
	b := s.books[o.Symbol]
	if b == nil {
		b = &orderBook{}
		s.books[o.Symbol] = b
	}
	b.tree(o.Side).Add(o.Price, o.Amount)
	s.orders[o.ID] = o
	return nil
}

func (s *Store) Remove(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[id]
	if !ok {
		return model.ErrOrderNotFound
	}
	b := s.books[o.Symbol]
	if !b.tree(o.Side).Remove(o.Price, o.Amount) {
		panic("store: inconsistent order index")
	}
	delete(s.orders, id)
	s.deleted[id] = struct{}{}
	if b.buy.Empty() && b.sell.Empty() {
		delete(s.books, o.Symbol)
	}
	return nil
}

func (s *Store) CalculatePrice(symbol string, side model.Side, amount int64) (int64, error) {
	if symbol == "" || !side.Valid() || amount <= 0 {
		return 0, model.ErrInvalidRequest
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	b := s.books[symbol]
	if b == nil {
		return 0, model.ErrSymbolNotFound
	}
	t := b.tree(side)
	if t.Empty() {
		return 0, model.ErrEmptySide
	}
	value, ok := t.Quote(amount, side == model.Sell)
	if !ok {
		return 0, model.ErrInsufficientQuantity
	}
	if !value.IsInt64() {
		return 0, model.ErrPriceOverflow
	}
	return value.Int64(), nil
}
