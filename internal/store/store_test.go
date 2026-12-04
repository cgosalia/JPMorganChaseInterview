package store

import (
	"errors"
	"math"
	"order-management/internal/model"
	"sync"
	"sync/atomic"
	"testing"
)

func order(id int64, symbol string, side model.Side, amount, price int64) model.Order {
	return model.Order{ID: id, Symbol: symbol, Side: side, Amount: amount, Price: price}
}
func add(t testing.TB, s *Store, o model.Order) {
	t.Helper()
	if err := s.Add(o); err != nil {
		t.Fatal(err)
	}
}
func quote(t testing.TB, s *Store, sym string, side model.Side, a, want int64) {
	t.Helper()
	got, err := s.CalculatePrice(sym, side, a)
	if err != nil || got != want {
		t.Fatalf("quote %s %s %d: got %d %v want %d", sym, side, a, got, err, want)
	}
}

func TestExamplesAndIsolation(t *testing.T) {
	s := New()
	for _, o := range []model.Order{order(1, "JPM", model.Buy, 20, 20), order(4, "JPM", model.Buy, 10, 21), order(2, "GOOG", model.Sell, 12, 25), order(3, "AMZN", model.Sell, 7, 10), order(5, "JPM", model.Sell, 10, 30), order(6, "JPM", model.Sell, 15, 25)} {
		add(t, s, o)
	}
	for _, x := range [][2]int64{{10, 200}, {20, 400}, {22, 442}, {22, 442}, {30, 610}} {
		quote(t, s, "JPM", model.Buy, x[0], x[1])
	}
	quote(t, s, "JPM", model.Sell, 12, 350)
	add(t, s, order(7, "JPM", model.Buy, 15, 20))
	quote(t, s, "JPM", model.Buy, 40, 805)
	if err := s.Remove(1); err != nil {
		t.Fatal(err)
	}
	quote(t, s, "JPM", model.Buy, 16, 321)
	if err := s.Remove(7); err != nil {
		t.Fatal(err)
	}
	quote(t, s, "JPM", model.Buy, 1, 21)
	if err := s.Remove(4); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CalculatePrice("JPM", model.Buy, 1); !errors.Is(err, model.ErrEmptySide) {
		t.Fatal(err)
	}
	quote(t, s, "GOOG", model.Sell, 1, 25)
}

func TestErrorsAndIDReuse(t *testing.T) {
	s := New()
	o := order(1, "JPM", model.Buy, 5, 20)
	add(t, s, o)
	if err := s.Add(order(1, "OTHER", model.Sell, 9, 9)); !errors.Is(err, model.ErrOrderExists) {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		sym    string
		side   model.Side
		amount int64
		want   error
	}{{"JPM", model.Buy, 6, model.ErrInsufficientQuantity}, {"JPM", model.Sell, 1, model.ErrEmptySide}, {"ABSENT", model.Buy, 1, model.ErrSymbolNotFound}, {"JPM", model.Buy, 0, model.ErrInvalidRequest}} {
		if _, err := s.CalculatePrice(tc.sym, tc.side, tc.amount); !errors.Is(err, tc.want) {
			t.Fatalf("got %v want %v", err, tc.want)
		}
	}
	if err := s.Remove(1); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(1); !errors.Is(err, model.ErrOrderNotFound) {
		t.Fatal(err)
	}
	if err := s.Add(o); !errors.Is(err, model.ErrOrderExists) {
		t.Fatal(err)
	}
	if _, err := s.CalculatePrice("JPM", model.Buy, 1); !errors.Is(err, model.ErrSymbolNotFound) {
		t.Fatal(err)
	}
	if err := s.Add(order(2, "JPM", model.Buy, -1, 1)); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatal(err)
	}
}

func TestOverflow(t *testing.T) {
	s := New()
	add(t, s, order(1, "JPM", model.Buy, math.MaxInt64, 1))
	add(t, s, order(2, "JPM", model.Buy, math.MaxInt64, 1))
	add(t, s, order(3, "JPM", model.Buy, math.MaxInt64, math.MaxInt64))
	quote(t, s, "JPM", model.Buy, math.MaxInt64, math.MaxInt64)
	add(t, s, order(4, "JPM", model.Sell, 3, math.MaxInt64))
	quote(t, s, "JPM", model.Sell, 1, math.MaxInt64)
	if _, err := s.CalculatePrice("JPM", model.Sell, 2); !errors.Is(err, model.ErrPriceOverflow) {
		t.Fatal(err)
	}
}

func TestConcurrentDuplicate(t *testing.T) {
	s := New()
	var wg sync.WaitGroup
	var wins atomic.Int64
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.Add(order(1, "JPM", model.Buy, 1, 10))
			if err == nil {
				wins.Add(1)
			} else if !errors.Is(err, model.ErrOrderExists) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal(wins.Load())
	}
	quote(t, s, "JPM", model.Buy, 1, 10)
}

func TestConcurrentCoherentReads(t *testing.T) {
	s := New()
	add(t, s, order(1, "JPM", model.Buy, 100, 20))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 2000; j++ {
				p, err := s.CalculatePrice("JPM", model.Buy, 20)
				if err != nil || (p != 400 && p != 380) {
					t.Errorf("non-coherent price %d %v", p, err)
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := int64(2); i < 1002; i++ {
			if err := s.Add(order(i, "JPM", model.Buy, 10, 18)); err != nil {
				t.Error(err)
				return
			}
			if err := s.Remove(i); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	wg.Wait()
	quote(t, s, "JPM", model.Buy, 20, 400)
}
