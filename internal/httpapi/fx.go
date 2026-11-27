package httpapi

import (
	"context"

	"github.com/alekseibaryshnikov/money-money/internal/fx"
	"github.com/alekseibaryshnikov/money-money/internal/httpapi/gen"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
)

func fxInfoToAPI(i ledger.FXInfo) gen.FxInfo {
	return gen.FxInfo{
		Rate:   i.Rate.StringFixed(fx.RateScale),
		Base:   i.Base,
		Quote:  i.Quote,
		Source: i.Source,
		AsOf:   i.AsOf.UTC(),
	}
}

func (s *Server) GetFxRate(ctx context.Context, req gen.GetFxRateRequestObject) (gen.GetFxRateResponseObject, error) {
	r, err := s.ledger.Rate(ctx, req.Params.Base, req.Params.Quote)
	if err != nil {
		return nil, err
	}
	return gen.GetFxRate200JSONResponse{
		Base:   r.Base,
		Quote:  r.Quote,
		Rate:   r.Value.StringFixed(fx.RateScale),
		Source: r.Source,
		AsOf:   r.AsOf.UTC(),
	}, nil
}

func (s *Server) GetFxQuote(ctx context.Context, req gen.GetFxQuoteRequestObject) (gen.GetFxQuoteResponseObject, error) {
	q, err := s.ledger.Quote(ctx, req.Params.SourceCurrency, req.Params.DestCurrency, req.Params.Amount)
	if err != nil {
		return nil, err
	}
	return gen.GetFxQuote200JSONResponse{
		SourceAmount:   q.Source.String(),
		SourceCurrency: q.Source.Currency.Code,
		DestAmount:     q.Dest.String(),
		DestCurrency:   q.Dest.Currency.Code,
		Rate:           q.Rate.StringFixed(fx.RateScale),
		Source:         q.FXInfo.Source,
		AsOf:           q.AsOf.UTC(),
	}, nil
}
