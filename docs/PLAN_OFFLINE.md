---
PLAN: "feat: SendFileKeyed — a queued file upload carries its Idempotency-Key"
EXECUTOR: jules
REVIEWER: none
---

> Read AGENTS.md at the repo root before any change.
> **Finish by yourself:** when the delivery check passes, commit, push and open the pull request. Never ask whether to
> proceed or finalize — nobody answers, and a session that waits ends without your work.

# rpc — SendFileKeyed (offline-first F1, part A)

Master: `veltylabs/mjosefa-cms/docs/OFFLINE_FIRST_MASTER_PLAN.md` (D4). `dbsync` queues a photo taken without network
and uploads it when the server answers; a resend (the server restarted before answering) must store it once. `CallKeyed`
does that for JSON writes; nothing does it for a file.

## Tools

```bash
go install webtyp.com/devflow/cmd/gotest@latest
export PATH="$PATH:$(go env GOPATH)/bin"
```

Environment: `GOPRIVATE=webtyp.com/*,github.com/veltylabs/*`, `GOFLAGS=-mod=mod`. Never write a `go.sum` line by hand.

## Design gate

1. **Prior art:** `CallKeyed` in this repo (same key rule); Stripe's Idempotency-Key on any POST.
2. **Novice-name test:** `SendFileKeyed` = `SendFile` + key, as `CallKeyed` = `Call` + key.
3. **Complexity ledger:** +1 method; `SendFile` and it share one unexported `sendFile`.
4. **Where it belongs:** `rpc` owns how an operation travels over HTTP.
5. **What it deletes:** nothing (the body of `SendFile` moves into `sendFile`).

## Public API added

```go
func (c *Caller) SendFileKeyed(op router.Operation, key, query string, file []byte, into model.Decodable, done func(err error))
```

`query` is the record's fields already encoded (`router.EncodeQuery`), as a queue stores them. `key == ""` → `done`
receives an `*Error` with `Status 0` and the text of the existing constant `msgKeyRequired`; nothing is sent.

## Stage 1 — tests, then the method (apply exactly)

```diff
--- a/caller.go
+++ b/caller.go
@@ -89,6 +89,32 @@
 //
 //	caller.SendFile(router.Operation{Module: "clinical_encounter", Entity: "visit_photo", Action: model.Create}, &photo, data, &photo, done)
 func (c *Caller) SendFile(op router.Operation, fields model.Encodable, file []byte, into model.Decodable, done func(err error)) {
+	query := ""
+	if fields != nil && !fields.IsNil() {
+		q, err := router.EncodeQuery(fields)
+		if err != nil {
+			c.fail(done, err.Error())
+			return
+		}
+		query = q
+	}
+	c.sendFile(op, "", query, file, into, done)
+}
+
+// SendFileKeyed is SendFile for a queue: the record's fields arrive already encoded as a query (as the queue stored
+// them) and the request carries router.HeaderIdempotencyKey = key, so a server running the idempotency middleware
+// stores a resent file once. key == "" reaches done as an *Error with Status 0 and nothing is sent.
+//
+//	caller.SendFileKeyed(op, mutationID, "caption=Knee&id=1733.2", data, nil, done)
+func (c *Caller) SendFileKeyed(op router.Operation, key, query string, file []byte, into model.Decodable, done func(err error)) {
+	if key == "" {
+		c.fail(done, msgKeyRequired)
+		return
+	}
+	c.sendFile(op, key, query, file, into, done)
+}
+
+func (c *Caller) sendFile(op router.Operation, key, query string, file []byte, into model.Decodable, done func(err error)) {
 	method, path, ok := requestOf(DefaultPrefix, op)
 	if !ok {
 		c.fail(done, msgBadOp+op.String())
@@ -99,17 +125,14 @@
 		return
 	}
 	url := c.origin + path
-	if fields != nil && !fields.IsNil() {
-		query, err := router.EncodeQuery(fields)
-		if err != nil {
-			c.fail(done, err.Error())
-			return
-		}
-		if query != "" {
-			url += "?" + query
-		}
+	if query != "" {
+		url += "?" + query
+	}
+	req := fetch.Post(url).ContentTypeBinary().Body(file)
+	if key != "" {
+		req.Header(router.HeaderIdempotencyKey, key)
 	}
-	fetch.Post(url).ContentTypeBinary().Body(file).Send(c.answer(into, done))
+	req.Send(c.answer(into, done))
 }
 
 func (c *Caller) fail(done func(err error), text string) {
@@ -184,7 +207,7 @@
 		done(nil, "", &Error{Status: 0, Body: msgBadOp + op.String()})
 		return
 	}
-	fetch.Get(c.origin+path+"?id="+router.QueryEscape(id)).Send(func(resp *fetch.Response, err error) {
+	fetch.Get(c.origin + path + "?id=" + router.QueryEscape(id)).Send(func(resp *fetch.Response, err error) {
 		if err != nil {
 			done(nil, "", &Error{Status: 0, Body: err.Error()})
 			return
--- a/tests/sendfile_test.go
+++ b/tests/sendfile_test.go
@@ -2,6 +2,9 @@
 
 import (
 	"bytes"
+	"io"
+	"net/http"
+	"net/http/httptest"
 	"testing"
 	"time"
 
@@ -177,3 +180,37 @@
 		t.Fatal("timeout")
 	}
 }
+
+// SendFileKeyed carries the queue's key as the Idempotency-Key header, the stored query as is and the file as the body.
+func TestSendFileKeyed_SendsKeyQueryAndBody(t *testing.T) {
+	type seen struct {
+		key, query string
+		body       []byte
+	}
+	got := make(chan seen, 1)
+	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
+		body, _ := io.ReadAll(r.Body)
+		got <- seen{r.Header.Get(router.HeaderIdempotencyKey), r.URL.RawQuery, body}
+		w.Write([]byte("{}"))
+	}))
+	defer srv.Close()
+	done := make(chan error, 1)
+	rpc.NewCaller(srv.URL).SendFileKeyed(router.Operation{Module: "album", Entity: "photo", Action: model.Create},
+		"m1", "caption=Knee&id=p1", []byte{1, 2, 3}, nil, func(err error) { done <- err })
+	if err := <-done; err != nil {
+		t.Fatalf("SendFileKeyed: %v", err)
+	}
+	s := <-got
+	if s.key != "m1" || s.query != "caption=Knee&id=p1" || !bytes.Equal(s.body, []byte{1, 2, 3}) {
+		t.Fatalf("server saw key %q query %q body %v", s.key, s.query, s.body)
+	}
+}
+
+// Without a key nothing leaves: a queue must never send a file it could not deduplicate.
+func TestSendFileKeyed_NeedsAKey(t *testing.T) {
+	var gotErr error
+	rpc.NewCaller("http://unused.invalid").SendFileKeyed(router.Operation{Module: "album", Entity: "photo", Action: model.Create}, "", "", []byte{1}, nil, func(err error) { gotErr = err })
+	if e, ok := gotErr.(*rpc.Error); !ok || e.Status != 0 {
+		t.Fatalf("err = %v, want an *rpc.Error with Status 0", gotErr)
+	}
+}
```

## Stage 2 — documentation

- `README.md`: in the section that shows `SendFile`, add one line and the example:
  `caller.SendFileKeyed(op, mutationID, "caption=Knee&id=1733.2", data, nil, done) // a queue's upload: sent once`.
- `docs/TESTS.md`: rows
  `| [TestSendFileKeyed_SendsKeyQueryAndBody](../tests/sendfile_test.go) | a keyed upload carries the key header, the stored query and the file |` and
  `| [TestSendFileKeyed_NeedsAKey](../tests/sendfile_test.go) | without a key nothing is sent |`.

## Delivery check

1. `gotest` passes (root and `tests/`). A PR that does not compile, or whose tests could not run, is a failed delivery.
2. `grep -n "fetch.Post(url).ContentTypeBinary()" caller.go` → exactly one line, inside `sendFile`.

Commit after every stage; never run `git reset`, `git restore`, `git checkout -- <file>` or `git stash`.

## Stages

| Stage | Files | Done when |
|---|---|---|
| 1 | `caller.go`, `tests/sendfile_test.go` | the two `TestSendFileKeyed_*` and the existing `TestSendFile_*` pass |
| 2 | `README.md`, `docs/TESTS.md` | delivery check passes |
