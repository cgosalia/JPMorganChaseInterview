// Package service exposes the three business operations independently of HTTP.
package service

import (
	"order-management/internal/model"
	"time"
)

type Store interface {
	Add(model.Order) error
	Remove(int64) error
	CalculatePrice(string, model.Side, int64) (int64, error)
}

type OrderManager struct{ store Store }

func New(s Store) *OrderManager { return &OrderManager{store: s} }

func (m *OrderManager) AddOrder(o model.Order) error {
	o.CreatedAt = time.Now().UnixMilli()
	return m.store.Add(o)
}
func (m *OrderManager) RemoveOrder(id int64) error { return m.store.Remove(id) }
func (m *OrderManager) CalculatePrice(symbol string, side model.Side, amount int64) (int64, error) {
	return m.store.CalculatePrice(symbol, side, amount)
}
