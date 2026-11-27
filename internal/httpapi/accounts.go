package httpapi

import (
	"context"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/oapi-codegen/nullable"

	"github.com/alekseibaryshnikov/money-money/internal/account"
	"github.com/alekseibaryshnikov/money-money/internal/httpapi/gen"
)

const defaultPageSize = 50

func toAPI(a account.Account) gen.Account {
	out := gen.Account{
		Id:        a.ID,
		Currency:  a.Balance.Currency.Code,
		Balance:   a.Balance.String(),
		Status:    gen.AccountStatus(a.Status),
		Version:   a.Version,
		CreatedAt: a.CreatedAt.UTC(),
		UpdatedAt: a.UpdatedAt.UTC(),
		Label:     nullableString(a.Label),
		OwnerRef:  nullableString(a.OwnerRef),
	}
	if a.ClosedAt != nil {
		out.ClosedAt = nullable.NewNullableWithValue(a.ClosedAt.UTC())
	} else {
		out.ClosedAt = nullable.NewNullNullable[time.Time]()
	}
	return out
}

func nullableString(s *string) nullable.Nullable[string] {
	if s == nil {
		return nullable.NewNullNullable[string]()
	}
	return nullable.NewNullableWithValue(*s)
}

func etag(version int64) *string {
	s := `"` + strconv.FormatInt(version, 10) + `"`
	return &s
}

// parseIfMatch accepts 7, "7" and W/"7".
func parseIfMatch(v string) (int64, error) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "W/")
	v = strings.Trim(v, `"`)
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 {
		return 0, badRequest("If-Match must be the account version, e.g. \"3\"")
	}
	return n, nil
}

// Cursors are opaque to clients; internally they are the base64url of the last id seen.
func encodeCursor(id uuid.UUID) string { return base64.RawURLEncoding.EncodeToString(id[:]) }

func decodeCursor(s string) (uuid.UUID, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return uuid.Nil, badRequest("invalid cursor")
	}
	id, err := uuid.FromBytes(b)
	if err != nil {
		return uuid.Nil, badRequest("invalid cursor")
	}
	return id, nil
}

func (s *Server) CreateAccount(ctx context.Context, req gen.CreateAccountRequestObject) (gen.CreateAccountResponseObject, error) {
	if req.Body == nil {
		return nil, badRequest("request body is required")
	}
	p := account.CreateParams{
		Currency: req.Body.Currency,
		Label:    req.Body.Label,
		OwnerRef: req.Body.OwnerRef,
	}
	if req.Params.IdempotencyKey != nil {
		p.IdempotencyKey = *req.Params.IdempotencyKey
	}
	a, err := s.accounts.Create(ctx, p)
	if err != nil {
		return nil, err
	}
	return gen.CreateAccount201JSONResponse{Body: toAPI(a), Headers: gen.CreateAccount201ResponseHeaders{ETag: etag(a.Version)}}, nil
}

func (s *Server) GetAccount(ctx context.Context, req gen.GetAccountRequestObject) (gen.GetAccountResponseObject, error) {
	a, err := s.accounts.Get(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	return gen.GetAccount200JSONResponse{Body: toAPI(a), Headers: gen.GetAccount200ResponseHeaders{ETag: etag(a.Version)}}, nil
}

func (s *Server) ListAccounts(ctx context.Context, req gen.ListAccountsRequestObject) (gen.ListAccountsResponseObject, error) {
	f := account.ListFilter{Limit: defaultPageSize}
	if v := req.Params.Currency; v != nil {
		f.Currency = *v
	}
	if v := req.Params.Status; v != nil {
		f.Status = account.Status(*v)
	}
	if v := req.Params.OwnerRef; v != nil {
		f.OwnerRef = *v
	}
	if v := req.Params.Limit; v != nil {
		f.Limit = *v
	}
	if v := req.Params.Cursor; v != nil && *v != "" {
		after, err := decodeCursor(*v)
		if err != nil {
			return nil, err
		}
		f.After = after
	}
	page, err := s.accounts.List(ctx, f)
	if err != nil {
		return nil, err
	}
	out := gen.ListAccounts200JSONResponse{
		Items:      make([]gen.Account, 0, len(page.Items)),
		NextCursor: nullable.NewNullNullable[string](),
	}
	for _, a := range page.Items {
		out.Items = append(out.Items, toAPI(a))
	}
	if page.Next != uuid.Nil {
		out.NextCursor = nullable.NewNullableWithValue(encodeCursor(page.Next))
	}
	return out, nil
}

func (s *Server) UpdateAccount(ctx context.Context, req gen.UpdateAccountRequestObject) (gen.UpdateAccountResponseObject, error) {
	if req.Body == nil {
		return nil, badRequest("request body is required")
	}
	version, err := parseIfMatch(req.Params.IfMatch)
	if err != nil {
		return nil, err
	}
	var p account.Patch
	patchText := func(n nullable.Nullable[string]) *string {
		if !n.IsSpecified() {
			return nil
		}
		v := "" // null clears the value
		if !n.IsNull() {
			v = n.MustGet()
		}
		return &v
	}
	p.Label = patchText(req.Body.Label)
	p.OwnerRef = patchText(req.Body.OwnerRef)
	if st := req.Body.Status; st != nil {
		v := account.Status(*st)
		p.Status = &v
	}
	if p.Label == nil && p.OwnerRef == nil && p.Status == nil {
		return nil, badRequest("at least one of label, owner_ref, status is required")
	}
	a, err := s.accounts.Update(ctx, req.Id, version, p)
	if err != nil {
		return nil, err
	}
	return gen.UpdateAccount200JSONResponse{Body: toAPI(a), Headers: gen.UpdateAccount200ResponseHeaders{ETag: etag(a.Version)}}, nil
}

func (s *Server) CloseAccount(ctx context.Context, req gen.CloseAccountRequestObject) (gen.CloseAccountResponseObject, error) {
	if err := s.accounts.Close(ctx, req.Id); err != nil {
		return nil, err
	}
	return gen.CloseAccount204Response{}, nil
}

func (s *Server) ListCurrencies(ctx context.Context, _ gen.ListCurrenciesRequestObject) (gen.ListCurrenciesResponseObject, error) {
	cs, err := s.accounts.Currencies(ctx)
	if err != nil {
		return nil, err
	}
	out := gen.ListCurrencies200JSONResponse{Items: make([]gen.Currency, 0, len(cs))}
	for _, c := range cs {
		out.Items = append(out.Items, gen.Currency{Code: c.Code, MinorUnits: int(c.MinorUnits)})
	}
	return out, nil
}
