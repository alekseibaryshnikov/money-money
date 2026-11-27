package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func do(h http.Handler, path string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthz(t *testing.T) {
	rec := do(NewHandler(Deps{Log: quietLog(), DB: fakePinger{}}), "/healthz", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestReadyz(t *testing.T) {
	if c := do(NewHandler(Deps{Log: quietLog(), DB: fakePinger{}}), "/readyz", nil).Code; c != http.StatusOK {
		t.Fatalf("ready: got %d", c)
	}
	if c := do(NewHandler(Deps{Log: quietLog(), DB: fakePinger{errors.New("down")}}), "/readyz", nil).Code; c != http.StatusServiceUnavailable {
		t.Fatalf("not ready: got %d", c)
	}
}

func TestRequestID(t *testing.T) {
	h := NewHandler(Deps{Log: quietLog(), DB: fakePinger{}})
	if id := do(h, "/healthz", nil).Header().Get(HeaderRequestID); len(id) != 24 {
		t.Fatalf("generated id = %q", id)
	}
	if id := do(h, "/healthz", map[string]string{HeaderRequestID: "abc"}).Header().Get(HeaderRequestID); id != "abc" {
		t.Fatalf("propagated id = %q", id)
	}
}

func TestRecoverer(t *testing.T) {
	h := requestID(recoverer(quietLog())(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})))
	if c := do(h, "/", nil).Code; c != http.StatusInternalServerError {
		t.Fatalf("got %d", c)
	}
}
