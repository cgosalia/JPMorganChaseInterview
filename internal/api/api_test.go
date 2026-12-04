package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"order-management/internal/model"
	"strings"
	"testing"
)

type stubManager struct {
	added   model.Order
	removed int64
	symbol  string
	side    model.Side
	amount  int64
	total   int64
	err     error
	calls   int
}

func (s *stubManager) AddOrder(o model.Order) error {
	s.added = o
	s.calls++
	return s.err
}
func (s *stubManager) RemoveOrder(id int64) error {
	s.removed = id
	s.calls++
	return s.err
}
func (s *stubManager) CalculatePrice(symbol string, side model.Side, amount int64) (int64, error) {
	s.symbol, s.side, s.amount = symbol, side, amount
	s.calls++
	return s.total, s.err
}

func request(t *testing.T, manager *stubManager, method, path, body string, status int, code string) *httptest.ResponseRecorder {
	t.Helper()
	h := New(manager, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: got %d body=%s want=%d", method, path, w.Code, w.Body, status)
	}
	if code != "" {
		var e apiError
		if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Code != code {
			t.Fatalf("got %s want %s", w.Body, code)
		}
	}
	return w
}

const validOrder = `{"orderId":1,"symbol":"JPM","side":"BUY","amount":20,"price":20}`

func TestAddHandler(t *testing.T) {
	s := &stubManager{}
	w := request(t, s, "POST", "/v1/orders", validOrder, 201, "")
	var a addResponse
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.ID != 1 {
		t.Fatal(w.Body.String())
	}
	if s.added != (model.Order{ID: 1, Symbol: "JPM", Side: model.Buy, Amount: 20, Price: 20}) || s.calls != 1 {
		t.Fatalf("unexpected service call: %+v", s)
	}
}

func TestRemoveHandler(t *testing.T) {
	s := &stubManager{}
	w := request(t, s, "DELETE", "/v1/orders/-9223372036854775808", "", 204, "")
	if w.Body.Len() != 0 || s.removed != -9223372036854775808 || s.calls != 1 {
		t.Fatalf("unexpected deletion: %+v, %s", s, w.Body)
	}
}

func TestPriceHandler(t *testing.T) {
	s := &stubManager{total: 442}
	w := request(t, s, "GET", "/v1/prices?symbol=JPM&side=BUY&amount=22", "", 200, "")
	var p priceResponse
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || p.TotalPrice != 442 || p.Amount != 22 || p.Symbol != "JPM" || p.Side != model.Buy {
		t.Fatal(w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing no-store")
	}
	if s.symbol != "JPM" || s.side != model.Buy || s.amount != 22 || s.calls != 1 {
		t.Fatalf("unexpected service call: %+v", s)
	}
}

func TestHandlerErrors(t *testing.T) {
	for _, tc := range []struct {
		method, path, body string
		err                error
		status             int
		code               string
	}{
		{"POST", "/v1/orders", validOrder, model.ErrOrderExists, 409, "ORDER_ALREADY_EXISTS"},
		{"POST", "/v1/orders", validOrder, model.ErrInvalidRequest, 400, "INVALID_REQUEST"},
		{"DELETE", "/v1/orders/1", "", model.ErrOrderNotFound, 404, "ORDER_NOT_FOUND"},
		{"GET", "/v1/prices?symbol=JPM&side=BUY&amount=22", "", model.ErrSymbolNotFound, 404, "SYMBOL_NOT_FOUND"},
		{"GET", "/v1/prices?symbol=JPM&side=BUY&amount=22", "", model.ErrEmptySide, 404, "ORDER_BOOK_SIDE_EMPTY"},
		{"GET", "/v1/prices?symbol=JPM&side=BUY&amount=22", "", model.ErrInsufficientQuantity, 422, "INSUFFICIENT_QUANTITY"},
		{"GET", "/v1/prices?symbol=JPM&side=BUY&amount=22", "", model.ErrPriceOverflow, 422, "PRICE_OVERFLOW"},
		{"GET", "/v1/prices?symbol=JPM&side=BUY&amount=22", "", errors.New("unexpected"), 500, "INTERNAL_ERROR"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			request(t, &stubManager{err: tc.err}, tc.method, tc.path, tc.body, tc.status, tc.code)
		})
	}
}

func TestMalformedRequests(t *testing.T) {
	s := &stubManager{}
	for _, bad := range []string{`null`, `{}`, `{"orderId":null,"symbol":"X","side":"BUY","amount":1,"price":1}`, `{"orderId":9223372036854775808,"symbol":"X","side":"BUY","amount":1,"price":1}`, validOrder + `{}`} {
		request(t, s, "POST", "/v1/orders", bad, 400, "INVALID_REQUEST")
	}
	request(t, s, "DELETE", "/v1/orders/not-a-number", "", 400, "INVALID_REQUEST")
	for _, path := range []string{"/v1/prices", "/v1/prices?symbol=JPM&side=BUY&amount=no", "/v1/prices?symbol=JPM&side=BUY&amount=1&amount=2"} {
		request(t, s, "GET", path, "", 400, "INVALID_REQUEST")
	}
	if s.calls != 0 {
		t.Fatalf("malformed requests invoked service %d times", s.calls)
	}
}

func TestHealthHandlers(t *testing.T) {
	s := &stubManager{}
	request(t, s, "GET", "/healthz", "", http.StatusOK, "")
	request(t, s, "GET", "/readyz", "", http.StatusOK, "")
	if s.calls != 0 {
		t.Fatal("health handlers invoked service")
	}
}
