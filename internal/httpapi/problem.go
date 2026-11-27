package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/httpapi/gen"
	"github.com/alekseibaryshnikov/money-money/internal/idempotency"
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

var errNotImplemented = &problem{http.StatusNotImplemented, gen.InternalError, "Not implemented", "this endpoint is planned for a later phase"}

// classify maps any error to a problem. Unknown errors become an opaque 500: their text is
// logged, never sent to the client.
func classify(err error) *problem {
	var p *problem
	switch {
	case errors.As(err, &p):
		return p
	case errors.Is(err, account.ErrNotFound):
		return &problem{http.StatusNotFound, gen.AccountNotFound, "Account not found", ""}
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

// writeBadRequest handles request decoding and parameter binding failures.
func writeBadRequest(log *slog.Logger) func(w http.ResponseWriter, r *http.Request, err error) {
	h := writeProblem(log)
	return func(w http.ResponseWriter, r *http.Request, err error) {
		h(w, r, badRequest(err.Error()))
	}
}
