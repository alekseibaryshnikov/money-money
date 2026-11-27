package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/fx"
	"github.com/alekseibaryshnikov/money-money/internal/history"
	"github.com/alekseibaryshnikov/money-money/internal/httpapi/gen"
	"github.com/alekseibaryshnikov/money-money/internal/idempotency"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
	"github.com/alekseibaryshnikov/money-money/internal/money"
)

const errorTypeBase = "https://money-money/errors/"

// problem is an error that already knows its HTTP representation.
type problem struct {
	status int
	code   gen.ProblemCode
	title  string
	detail string
}

func (p *problem) Error() string { return p.title + ": " + p.detail }

func badRequest(detail string) error {
	return &problem{http.StatusBadRequest, gen.ValidationFailed, "Validation failed", detail}
}

// classify maps any error to a problem. Unknown errors become an opaque 500: their text is
// logged, never sent to the client.
func classify(err error) *problem {
	var p *problem
	var rej *ledger.Rejection
	switch {
	case errors.As(err, &p):
		return p
	case errors.Is(err, account.ErrNotFound):
		detail := ""
		if msg := err.Error(); msg != account.ErrNotFound.Error() { // wrapped: says which account
			detail = msg
		}
		return &problem{http.StatusNotFound, gen.AccountNotFound, "Account not found", detail}
	case errors.Is(err, history.ErrTransferNotFound):
		return &problem{http.StatusNotFound, gen.TransferNotFound, "Transfer not found", ""}
	case errors.Is(err, account.ErrVersionConflict):
		return &problem{http.StatusConflict, gen.VersionConflict, "Version conflict", "the account was modified; reload it and retry"}
	case errors.Is(err, account.ErrNotEmpty):
		return &problem{http.StatusConflict, gen.AccountNotEmpty, "Account not empty", "the balance must be zero to close an account"}
	case errors.Is(err, idempotency.ErrKeyReused):
		return &problem{http.StatusConflict, gen.IdempotencyKeyReused, "Idempotency key reused", "this key was already used with a different request"}
	case errors.Is(err, account.ErrNotActive):
		return &problem{http.StatusUnprocessableEntity, gen.AccountNotActive, "Account not active", "a closed account cannot be modified"}
	case errors.Is(err, account.ErrUnsupportedCurrency):
		return &problem{http.StatusBadRequest, gen.UnsupportedCurrency, "Unsupported currency", err.Error()}
	case errors.As(err, &rej):
		return rejectionProblem(rej)
	case errors.Is(err, ledger.ErrSameAccount):
		return &problem{http.StatusUnprocessableEntity, gen.SameAccount, "Same account", err.Error()}
	case errors.Is(err, ledger.ErrCurrencyMismatch):
		return &problem{http.StatusUnprocessableEntity, gen.CurrencyMismatch, "Currency mismatch", err.Error()}
	case errors.Is(err, ledger.ErrAmountTooSmall):
		return &problem{http.StatusUnprocessableEntity, gen.AmountTooSmall, "Amount too small", err.Error()}
	case errors.Is(err, fx.ErrUnavailable):
		return &problem{http.StatusServiceUnavailable, gen.FxRateUnavailable, "Exchange rate unavailable", err.Error()}
	case errors.Is(err, money.ErrInvalidAmount), errors.Is(err, money.ErrOverflow):
		return &problem{http.StatusBadRequest, gen.InvalidAmount, "Invalid amount", err.Error()}
	case errors.Is(err, account.ErrValidation):
		return &problem{http.StatusBadRequest, gen.ValidationFailed, "Validation failed", err.Error()}
	}
	return nil
}

func writeProblem(log *slog.Logger) func(w http.ResponseWriter, r *http.Request, err error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		p := classify(err)
		if p == nil {
			log.ErrorContext(r.Context(), "unhandled error",
				"request_id", RequestIDFrom(r.Context()), "error", err)
			p = &problem{http.StatusInternalServerError, gen.InternalError, "Internal error", ""}
		}
		body := gen.Problem{
			Type:   errorTypeBase + string(p.code),
			Title:  p.title,
			Status: p.status,
			Code:   p.code,
		}
		if p.detail != "" {
			body.Detail = &p.detail
		}
		if id := RequestIDFrom(r.Context()); id != "" {
			body.RequestId = &id
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(p.status)
		_ = json.NewEncoder(w).Encode(body)
	}
}

func rejectionProblem(r *ledger.Rejection) *problem {
	switch r.Kind {
	case ledger.RejectInsufficientFunds:
		return &problem{http.StatusUnprocessableEntity, gen.InsufficientFunds, "Insufficient funds", r.Detail}
	case ledger.RejectAccountNotActive:
		return &problem{http.StatusUnprocessableEntity, gen.AccountNotActive, "Account not active", r.Detail}
	}
	return &problem{http.StatusUnprocessableEntity, gen.InternalError, "Rejected", r.Detail}
}

// writeBadRequest handles request decoding and parameter binding failures.
func writeBadRequest(log *slog.Logger) func(w http.ResponseWriter, r *http.Request, err error) {
	h := writeProblem(log)
	return func(w http.ResponseWriter, r *http.Request, err error) {
		h(w, r, badRequest(err.Error()))
	}
}
