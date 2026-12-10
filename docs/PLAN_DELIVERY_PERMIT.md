---
PLAN: "feat: Caller.WithHeader and rpc.Route — a queued write carries its delivery permit"
EXECUTOR: local
REVIEWER: none
---

> Read AGENTS.md at the repo root before any change.
> **Local execution:** when the delivery check passes, mark this repo 🟢 local in the master's F2a row and stop. Never
> push, tag or publish: the owner publishes the whole tree at the end (skill `master-plan` «Local execution»).

# rpc — WithHeader and Route (offline-first F2a, part 1 of 3)

Master: `veltylabs/mjosefa-cms/docs/OFFLINE_FIRST_MASTER_PLAN.md` (D14). A doctor writes without network, signs out
and leaves; the device must still deliver what she wrote. `dbsync` signs each write when it is written
(`auth/devicepermit`) and sends the signature later in one header. Today `Caller` sends no header of the caller's
choice, and the method and path of an operation are only known inside `rpc` (`requestOf`, unexported), so a signer
cannot sign them.

Runs first; `auth` (part 2) and `dbsync` (part 3) follow. `rpc` has local work of F1a (`SendFileKeyed`): keep it.

## Tools

```bash
go install webtyp.com/devflow/cmd/gotest@latest
export PATH="$PATH:$(go env GOPATH)/bin"
```

Environment: `GOPRIVATE=webtyp.com/*,github.com/veltylabs/*`, `GOFLAGS=-mod=mod`. Never write a `go.sum` line by hand.

## Design gate

1. **Prior art:** `fetch.Request.Header` (`webtyp/fetch/fetch.go:80`); `http.Client` callers wrapping a request with a
   credential; `requestOf` in this repo.
2. **Novice-name test:** `caller.WithHeader(name, value)` returns a caller that sends that header; `rpc.Route(op)` is
   the operation's route.
3. **Complexity ledger:** +1 method, +1 function, +1 unexported field; every request goes through one `dress`.
4. **Where it belongs:** `rpc` owns how an operation travels over HTTP.
5. **What it deletes:** nothing.

## Public API added

```go
func (c *Caller) WithHeader(name, value string) *Caller             // a copy; c is unchanged
func Route(op router.Operation) (method, path string, ok bool)      // = requestOf(DefaultPrefix, op)
```

## Stage 1 — the code (apply exactly)

`caller.go`:

```go
// Caller sends operations over HTTP. It implements router.Caller.
type Caller struct {
	origin  string
	headers []header // sent with every request (WithHeader)
}

// header is one request header WithHeader adds.
type header struct{ name, value string }
```

Above `Dispatch`:

```go
// WithHeader returns a copy of c that also sends the header name: value with every request; c is unchanged. A queue
// uses it to send a credential stored with one write (dbsync sends a delivery permit, auth/devicepermit).
//
//	caller.WithHeader(devicepermit.Header, value).CallKeyed(op, mutationID, body, nil, done)
func (c *Caller) WithHeader(name, value string) *Caller {
	headers := make([]header, len(c.headers), len(c.headers)+1)
	copy(headers, c.headers)
	return &Caller{origin: c.origin, headers: append(headers, header{name: name, value: value})}
}

// dress adds the headers of WithHeader to req.
func (c *Caller) dress(req *fetch.Request) *fetch.Request {
	for _, h := range c.headers {
		req.Header(h.name, h.value)
	}
	return req
}
```

Then the three places that build a request:

- `sendFile`: `req := fetch.Post(url).ContentTypeBinary().Body(file)` → `req := c.dress(fetch.Post(url).ContentTypeBinary().Body(file))`
- `send`: right after the `switch method { … }` that builds `req`, add `c.dress(req)` (before the `if key != ""` that
  sets `router.HeaderIdempotencyKey`).
- `FetchFile`: `fetch.Get(c.origin+path+"?id="+router.QueryEscape(id)).Send(` →
  `c.dress(fetch.Get(c.origin + path + "?id=" + router.QueryEscape(id))).Send(`

`request.go`, above `requestOf`:

```go
// Route is the HTTP method and path of an operation under DefaultPrefix, exactly as Caller sends it and Mount
// serves it; an invalid operation has none. A client that signs a request before sending it signs these.
//
//	method, path, ok := rpc.Route(router.Operation{Module: "agenda", Entity: "patient", Action: model.Create}) // POST /api/agenda/patient
func Route(op router.Operation) (method, path string, ok bool) { return requestOf(DefaultPrefix, op) }
```

## Stage 2 — tests

New `tests/header_test.go`:

```go
package rpc_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"webtyp.com/model"
	"webtyp.com/router"
	"webtyp.com/rpc"
)

// WithHeader sends its header with a keyed write and a keyed file, and leaves the caller it came from unchanged.
func TestWithHeader_SentWithEveryRequestOfTheCopy(t *testing.T) {
	got := make(chan string, 3)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Header.Get("Delivery-Permit")
		w.Write([]byte("{}"))
	}))
	defer srv.Close()
	plain := rpc.NewCaller(srv.URL)
	signed := plain.WithHeader("Delivery-Permit", "p1 c2ln")
	op := router.Operation{Module: "album", Entity: "photo", Action: model.Create}
	done := make(chan error, 1)

	signed.CallKeyed(op, "m1", []byte(`{"caption":"Knee"}`), nil, func(err error) { done <- err })
	if err := <-done; err != nil {
		t.Fatalf("CallKeyed: %v", err)
	}
	signed.SendFileKeyed(op, "m2", "id=p1", []byte{1, 2, 3}, nil, func(err error) { done <- err })
	if err := <-done; err != nil {
		t.Fatalf("SendFileKeyed: %v", err)
	}
	plain.CallKeyed(op, "m3", nil, nil, func(err error) { done <- err })
	if err := <-done; err != nil {
		t.Fatalf("CallKeyed (plain): %v", err)
	}
	for i, want := range []string{"p1 c2ln", "p1 c2ln", ""} {
		if h := <-got; h != want {
			t.Fatalf("request %d carried %q, want %q", i+1, h, want)
		}
	}
}

// Route is the method and path the caller sends and the server serves.
func TestRoute_IsWhatTheCallerSends(t *testing.T) {
	method, path, ok := rpc.Route(router.Operation{Module: "album", Entity: "photo", Action: model.Update})
	if !ok || method != "PATCH" || path != rpc.DefaultPrefix+"/album/photo" {
		t.Fatalf("Route = %q %q %v, want PATCH %s/album/photo", method, path, ok, rpc.DefaultPrefix)
	}
	if _, _, ok := rpc.Route(router.Operation{}); ok {
		t.Fatal("an invalid operation has a route")
	}
}
```

Rows to add at the end of `docs/TESTS.md`:

```markdown
| [TestWithHeader_SentWithEveryRequestOfTheCopy](../tests/header_test.go) | the copy sends its header with each request; the original sends none |
| [TestRoute_IsWhatTheCallerSends](../tests/header_test.go) | an operation's method and path; an invalid one has none |
```

## Stage 3 — documentation

`README.md`, in the section that lists `CallKeyed` / `SendFileKeyed`: one line each for `WithHeader` (a copy that sends
one more header with every request; `dbsync` sends a write's delivery permit with it) and `Route` (the method and path
an operation travels on, for a client that signs requests).

## Delivery check

```bash
gotest   # in rpc/: vet, race, tests and tests index ✅
grep -n "func (c \*Caller) WithHeader\|func Route" caller.go request.go   # → 2 lines
```
