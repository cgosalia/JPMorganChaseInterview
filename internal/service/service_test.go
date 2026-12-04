package service

import (
	"order-management/internal/model"
	"testing"
	"time"
)

type fakeStore struct {
	order   model.Order
	removed int64
}

func (f *fakeStore) Add(o model.Order) error                                 { f.order = o; return nil }
func (f *fakeStore) Remove(id int64) error                                   { f.removed = id; return nil }
func (f *fakeStore) CalculatePrice(string, model.Side, int64) (int64, error) { return 442, nil }
func TestService(t *testing.T) {
	f := &fakeStore{}
	m := New(f)
	before := time.Now().UnixMilli()
	if err := m.AddOrder(model.Order{ID: 1, CreatedAt: 42}); err != nil {
		t.Fatal(err)
	}
	if f.order.CreatedAt < before || f.order.CreatedAt > time.Now().UnixMilli() {
		t.Fatal("server timestamp not set")
	}
	if err := m.RemoveOrder(1); err != nil || f.removed != 1 {
		t.Fatal(err)
	}
	if got, err := m.CalculatePrice("JPM", model.Buy, 22); got != 442 || err != nil {
		t.Fatal(got, err)
	}
}
