package httpapi

import (
	"context"
	"encoding/base64"
	"strconv"

	"github.com/google/uuid"
	"github.com/oapi-codegen/nullable"

	"github.com/alekseibaryshnikov/money-money/internal/fx"
	"github.com/alekseibaryshnikov/money-money/internal/history"
	"github.com/alekseibaryshnikov/money-money/internal/httpapi/gen"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
)

func entryToAPI(e history.Entry) gen.Entry {
	out := gen.Entry{
		EntryId:               strconv.FormatInt(e.ID, 10),
		TransferId:            e.TransferID,
		Type:                  gen.TransferType(e.Type),
		Direction:             gen.Direction(e.Direction),
		Amount:                e.Amount.String(),
		Currency:              e.Amount.Currency.Code,
		BalanceAfter:          e.BalanceAfter.String(),
		CounterpartyAccountId: nullable.NewNullNullable[uuid.UUID](),
		Fx:                    nullable.NewNullNullable[gen.EntryFx](),
		Description:           nullableString(e.Description),
		CreatedAt:             e.CreatedAt.UTC(),
	}
	if e.Counterparty != nil {
		out.CounterpartyAccountId = nullable.NewNullableWithValue(*e.Counterparty)
	}
	if e.FX != nil {
		out.Fx = nullable.NewNullableWithValue(gen.EntryFx{
			Rate:              e.FX.Rate.StringFixed(fx.RateScale),
			ConvertedAmount:   e.FX.Converted.String(),
			ConvertedCurrency: e.FX.Converted.Currency.Code,
		})
	}
	return out
}

func encodeEntryCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(id, 10)))
}

func decodeEntryCursor(s string) (int64, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return 0, badRequest("invalid cursor")
	}
	n, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil || n < 1 {
		return 0, badRequest("invalid cursor")
	}
	return n, nil
}

func (s *Server) ListAccountEntries(ctx context.Context, req gen.ListAccountEntriesRequestObject) (gen.ListAccountEntriesResponseObject, error) {
	p := req.Params
	f := history.EntryFilter{From: p.From, To: p.To, Limit: defaultPageSize}
	if p.Type != nil {
		f.Type = ledger.Type(*p.Type)
	}
	if p.Direction != nil {
		f.Direction = history.Direction(*p.Direction)
	}
	if p.Limit != nil {
		f.Limit = *p.Limit
	}
	if p.Cursor != nil && *p.Cursor != "" {
		before, err := decodeEntryCursor(*p.Cursor)
		if err != nil {
			return nil, err
		}
		f.Before = before
	}
	page, err := s.history.Entries(ctx, req.Id, f)
	if err != nil {
		return nil, err
	}
	out := gen.ListAccountEntries200JSONResponse{
		Items:      make([]gen.Entry, 0, len(page.Items)),
		NextCursor: nullable.NewNullNullable[string](),
	}
	for _, e := range page.Items {
		out.Items = append(out.Items, entryToAPI(e))
	}
	if page.Next != 0 {
		out.NextCursor = nullable.NewNullableWithValue(encodeEntryCursor(page.Next))
	}
	return out, nil
}

func (s *Server) ListTransfers(ctx context.Context, req gen.ListTransfersRequestObject) (gen.ListTransfersResponseObject, error) {
	p := req.Params
	f := history.TransferFilter{From: p.From, To: p.To, Limit: defaultPageSize}
	if p.AccountId != nil {
		f.Account = *p.AccountId
	}
	if p.Type != nil {
		f.Type = ledger.Type(*p.Type)
	}
	if p.Limit != nil {
		f.Limit = *p.Limit
	}
	if p.Cursor != nil && *p.Cursor != "" {
		before, err := decodeCursor(*p.Cursor)
		if err != nil {
			return nil, err
		}
		f.Before = before
	}
	page, err := s.history.Transfers(ctx, f)
	if err != nil {
		return nil, err
	}
	out := gen.ListTransfers200JSONResponse{
		Items:      make([]gen.Transfer, 0, len(page.Items)),
		NextCursor: nullable.NewNullNullable[string](),
	}
	for _, t := range page.Items {
		out.Items = append(out.Items, transferToAPI(t))
	}
	if page.Next != uuid.Nil {
		out.NextCursor = nullable.NewNullableWithValue(encodeCursor(page.Next))
	}
	return out, nil
}

func (s *Server) GetTransfer(ctx context.Context, req gen.GetTransferRequestObject) (gen.GetTransferResponseObject, error) {
	t, err := s.history.Transfer(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	return gen.GetTransfer200JSONResponse(transferToAPI(t)), nil
}
