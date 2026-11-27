// Package httpapi exposes the service over HTTP.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/httpapi/gen"
)

// Pinger reports whether a dependency (the database) is reachable and ready.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Deps are the collaborators of the HTTP layer.
type Deps struct {
	Log      *slog.Logger
	DB       Pinger
	Accounts *account.Service
}

// Server implements gen.StrictServerInterface. Errors returned by its methods are turned
// into RFC 9457 problem responses in one place (problem.go).
type Server struct {
	log      *slog.Logger
	db       Pinger
	accounts *account.Service
}

var _ gen.StrictServerInterface = (*Server)(nil)

// NewHandler builds the root HTTP handler.
func NewHandler(d Deps) http.Handler {
	s := &Server{log: d.Log, db: d.DB, accounts: d.Accounts}

	api := gen.NewStrictHandlerWithOptions(s, nil, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  writeBadRequest(d.Log),
		ResponseErrorHandlerFunc: writeProblem(d.Log),
	})

	r := chi.NewRouter()
	r.Use(requestID, recoverer(d.Log), accessLog(d.Log))
	return gen.HandlerWithOptions(api, gen.ChiServerOptions{
		BaseRouter:       r,
		ErrorHandlerFunc: writeBadRequest(d.Log),
	})
}

func (s *Server) Healthz(context.Context, gen.HealthzRequestObject) (gen.HealthzResponseObject, error) {
	return gen.Healthz200Response{}, nil
}

func (s *Server) Readyz(ctx context.Context, _ gen.ReadyzRequestObject) (gen.ReadyzResponseObject, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := s.db.Ping(ctx); err != nil {
		s.log.WarnContext(ctx, "not ready", "error", err)
		return gen.Readyz503Response{}, nil
	}
	return gen.Readyz200Response{}, nil
}

// Endpoints below arrive in later phases (see docs/05-implementation-plan.md).

func (s *Server) ListAccountEntries(context.Context, gen.ListAccountEntriesRequestObject) (gen.ListAccountEntriesResponseObject, error) {
	return nil, errNotImplemented
}
func (s *Server) CreateDeposit(context.Context, gen.CreateDepositRequestObject) (gen.CreateDepositResponseObject, error) {
	return nil, errNotImplemented
}
func (s *Server) CreateWithdrawal(context.Context, gen.CreateWithdrawalRequestObject) (gen.CreateWithdrawalResponseObject, error) {
	return nil, errNotImplemented
}
func (s *Server) CreateTransfer(context.Context, gen.CreateTransferRequestObject) (gen.CreateTransferResponseObject, error) {
	return nil, errNotImplemented
}
func (s *Server) ListTransfers(context.Context, gen.ListTransfersRequestObject) (gen.ListTransfersResponseObject, error) {
	return nil, errNotImplemented
}
func (s *Server) GetTransfer(context.Context, gen.GetTransferRequestObject) (gen.GetTransferResponseObject, error) {
	return nil, errNotImplemented
}
func (s *Server) GetFxRate(context.Context, gen.GetFxRateRequestObject) (gen.GetFxRateResponseObject, error) {
	return nil, errNotImplemented
}
func (s *Server) GetFxQuote(context.Context, gen.GetFxQuoteRequestObject) (gen.GetFxQuoteResponseObject, error) {
	return nil, errNotImplemented
}
