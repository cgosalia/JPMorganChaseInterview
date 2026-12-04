// Package api translates the REST contract to business operations.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"order-management/internal/model"
	"strconv"
	"time"
)

const maxBody = 64 << 10 // 64 KiB is plenty for one order; a transport guardrail.

type OrderManager interface {
	AddOrder(model.Order) error
	RemoveOrder(int64) error
	CalculatePrice(string, model.Side, int64) (int64, error)
}

type handler struct {
	manager OrderManager
	logger  *slog.Logger
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type addRequest struct {
	ID     *int64     `json:"orderId"` // distinguish absent/null from valid zero
	Symbol string     `json:"symbol"`
	Side   model.Side `json:"side"`
	Amount int64      `json:"amount"`
	Price  int64      `json:"price"`
}

type addResponse struct {
	ID int64 `json:"orderId"`
}
type priceResponse struct {
	Symbol     string     `json:"symbol"`
	Side       model.Side `json:"side"`
	Amount     int64      `json:"amount"`
	TotalPrice int64      `json:"totalPrice"`
}

func New(manager OrderManager, logger *slog.Logger) http.Handler {
	h := &handler{manager: manager, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/orders", h.add)
	mux.HandleFunc("DELETE /v1/orders/{orderId}", h.remove)
	mux.HandleFunc("GET /v1/prices", h.price)
	mux.HandleFunc("GET /healthz", healthy)
	mux.HandleFunc("GET /readyz", healthy) // standalone starts with a complete empty book
	return h.logRequests(mux)
}

func healthy(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func invalid(w http.ResponseWriter) {
	writeJSON(w, http.StatusBadRequest, apiError{"INVALID_REQUEST", "Request could not be parsed or violates the input contract."})
}

func (h *handler) add(w http.ResponseWriter, r *http.Request) {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		mediaType, _, err := mime.ParseMediaType(ct)
		if err != nil || mediaType != "application/json" {
			invalid(w)
			return
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	dec := json.NewDecoder(r.Body)
	var req addRequest
	if err := dec.Decode(&req); err != nil || req.ID == nil {
		invalid(w)
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		invalid(w)
		return
	}
	if err := h.manager.AddOrder(model.Order{ID: *req.ID, Symbol: req.Symbol, Side: req.Side, Amount: req.Amount, Price: req.Price}); err != nil {
		h.fail(w, err, *req.ID, req.Symbol, req.Side)
		return
	}
	writeJSON(w, http.StatusCreated, addResponse{*req.ID})
}

func (h *handler) remove(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("orderId"), 10, 64)
	if err != nil {
		invalid(w)
		return
	}
	if err := h.manager.RemoveOrder(id); err != nil {
		h.fail(w, err, id, "", "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) price(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	q, parseErr := url.ParseQuery(r.URL.RawQuery)
	if parseErr != nil {
		invalid(w)
		return
	}
	if len(q["symbol"]) != 1 || len(q["side"]) != 1 || len(q["amount"]) != 1 {
		invalid(w)
		return
	}
	symbol, side := q.Get("symbol"), model.Side(q.Get("side"))
	amount, err := strconv.ParseInt(q.Get("amount"), 10, 64)
	if err != nil {
		invalid(w)
		return
	}
	price, err := h.manager.CalculatePrice(symbol, side, amount)
	if err != nil {
		h.fail(w, err, 0, symbol, side)
		return
	}
	writeJSON(w, http.StatusOK, priceResponse{symbol, side, amount, price})
}

func (h *handler) fail(w http.ResponseWriter, err error, id int64, symbol string, side model.Side) {
	var status int
	var e apiError
	switch {
	case errors.Is(err, model.ErrInvalidRequest):
		invalid(w)
		return
	case errors.Is(err, model.ErrOrderExists):
		status, e = 409, apiError{"ORDER_ALREADY_EXISTS", fmt.Sprintf("Order with ID %d already exists or was previously used.", id)}
	case errors.Is(err, model.ErrOrderNotFound):
		status, e = 404, apiError{"ORDER_NOT_FOUND", fmt.Sprintf("Order with ID %d does not exist.", id)}
	case errors.Is(err, model.ErrSymbolNotFound):
		status, e = 404, apiError{"SYMBOL_NOT_FOUND", fmt.Sprintf("No orders exist for symbol %s.", symbol)}
	case errors.Is(err, model.ErrEmptySide):
		status, e = 404, apiError{"ORDER_BOOK_SIDE_EMPTY", fmt.Sprintf("No %s orders available for symbol %s.", side, symbol)}
	case errors.Is(err, model.ErrInsufficientQuantity):
		status, e = 422, apiError{"INSUFFICIENT_QUANTITY", "Requested amount exceeds available quantity."}
	case errors.Is(err, model.ErrPriceOverflow):
		status, e = 422, apiError{"PRICE_OVERFLOW", "Calculated total exceeds the signed int64 range."}
	default:
		h.logger.Error("unexpected operation error", "error", err)
		status, e = 500, apiError{"INTERNAL_ERROR", "An unexpected error occurred."}
	}
	writeJSON(w, status, e)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status != 0 {
		return
	}
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}
func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (h *handler) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		h.logger.Debug("request", "method", r.Method, "path", r.URL.Path, "status", sw.status, "duration_us", time.Since(start).Microseconds())
	})
}
