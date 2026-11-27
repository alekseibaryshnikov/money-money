package httpapi

import (
	"context"

	"github.com/oapi-codegen/nullable"

	"github.com/alekseibaryshnikov/money-money/internal/httpapi/gen"
	"github.com/alekseibaryshnikov/money-money/internal/ledger"
)

const replayHeader = "true"

func legToAPI(l ledger.Leg) gen.TransferLeg {
	return gen.TransferLeg{AccountId: l.AccountID, Amount: l.Amount.String(), Currency: l.Amount.Currency.Code}
}

func transferToAPI(t ledger.Transfer) gen.Transfer {
	out := gen.Transfer{
		Id:          t.ID,
		Type:        gen.TransferType(t.Type),
		Status:      "completed",
		Source:      legToAPI(t.Source),
		Destination: legToAPI(t.Destination),
		Fx:          nullable.NewNullNullable[gen.FxInfo](),
		Description: nullableString(t.Description),
		CreatedAt:   t.CreatedAt.UTC(),
	}
	if t.FX != nil {
		out.Fx = nullable.NewNullableWithValue(fxInfoToAPI(*t.FX))
	}
	return out
}

func (s *Server) CreateTransfer(ctx context.Context, req gen.CreateTransferRequestObject) (gen.CreateTransferResponseObject, error) {
	if req.Body == nil {
		return nil, badRequest("request body is required")
	}
	res, err := s.ledger.Transfer(ctx, ledger.TransferInput{
		Source:         req.Body.SourceAccountId,
		Dest:           req.Body.DestAccountId,
		Amount:         req.Body.Amount,
		Currency:       req.Body.Currency,
		Description:    req.Body.Description,
		IdempotencyKey: req.Params.IdempotencyKey,
	})
	if err != nil {
		return nil, err
	}
	body := transferToAPI(res.Transfer)
	if res.Replayed {
		return gen.CreateTransfer200JSONResponse{TransferReplayJSONResponse: replay(body)}, nil
	}
	return gen.CreateTransfer201JSONResponse(body), nil
}

func (s *Server) CreateDeposit(ctx context.Context, req gen.CreateDepositRequestObject) (gen.CreateDepositResponseObject, error) {
	if req.Body == nil {
		return nil, badRequest("request body is required")
	}
	res, err := s.ledger.Deposit(ctx, fundingInput(req.Body, req.Params.IdempotencyKey))
	if err != nil {
		return nil, err
	}
	body := transferToAPI(res.Transfer)
	if res.Replayed {
		return gen.CreateDeposit200JSONResponse{TransferReplayJSONResponse: replay(body)}, nil
	}
	return gen.CreateDeposit201JSONResponse(body), nil
}

func (s *Server) CreateWithdrawal(ctx context.Context, req gen.CreateWithdrawalRequestObject) (gen.CreateWithdrawalResponseObject, error) {
	if req.Body == nil {
		return nil, badRequest("request body is required")
	}
	res, err := s.ledger.Withdraw(ctx, fundingInput(req.Body, req.Params.IdempotencyKey))
	if err != nil {
		return nil, err
	}
	body := transferToAPI(res.Transfer)
	if res.Replayed {
		return gen.CreateWithdrawal200JSONResponse{TransferReplayJSONResponse: replay(body)}, nil
	}
	return gen.CreateWithdrawal201JSONResponse(body), nil
}

func fundingInput(b *gen.FundingRequest, key string) ledger.FundingInput {
	return ledger.FundingInput{
		Account:        b.AccountId,
		Amount:         b.Amount,
		Currency:       b.Currency,
		Description:    b.Description,
		IdempotencyKey: key,
	}
}

func replay(body gen.Transfer) gen.TransferReplayJSONResponse {
	h := replayHeader
	return gen.TransferReplayJSONResponse{Body: body, Headers: gen.TransferReplayResponseHeaders{IdempotentReplay: &h}}
}
