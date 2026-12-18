# rpc: domain operations over plain HTTP
<img src="docs/img/badges.svg">

HTTP transport binding for [`crud.Module`](https://github.com/webtyp/crud) operations mounted via `rpc.Mount`.

## Why This Exists

`rpc` exposes domain operations as clean REST endpoints without manual route boilerplate. Both the client ([`Caller`](caller.go)) and the server ([`Mount`](mount.go)) share one canonical mapping ([`requestOf`](request.go)) from [`router.Operation`](https://github.com/webtyp/router), eliminating endpoint drift between frontend and backend.

### Without this vs. With this

- **Without this:** Every operation hides its verb in an ad-hoc URL suffix (such as `POST /api/agenda/patient_r` for reads and `POST /api/agenda/patient_c` for creates). Standard HTTP caching, proxies, and REST conventions are broken, while client and server URL parsers frequently diverge.
- **With this:** The HTTP method is the action and the path is the resource (`GET /api/agenda/patient`, `POST /api/agenda/patient`). One shared mapping governs client calls and server routes, mutations enforce JSON to prevent CSRF, and all responses carry `Cache-Control: no-store`.

## Before You Start

- Domain models define schema and permissions with [`webtyp.com/model`](https://github.com/webtyp/model).
- Domain modules implement `crud.Module` with `Definition()` and `MountOperations(reg crud.Registry)`.
- Client and server routers use [`webtyp.com/router`](https://github.com/webtyp/router).

## Step-by-Step Guide

### REST Operation Mapping

| `router.Operation.Action` | Method | Path | Arguments |
|---|---|---|---|
| `model.Create` | `POST` | `/api/<module>/<entity>` | JSON body `{records}` |
| `model.Read` | `GET` | `/api/<module>/<entity>` | Query string (`id`, `search`, `after`, `limit`, `filter.<field>`) |
| `model.Update` | `PATCH` | `/api/<module>/<entity>` | JSON body `{ids, fields, record}` |
| `model.Delete` | `DELETE` | `/api/<module>/<entity>` | JSON body `{ids}` |

### Reads retry, writes do not

`Caller.Call` retries only reads (`model.Read` / `GET`), up to 3 times, when the server did not answer (`Status == 0`) or answered `502`, `503`, or `504`. It waits using `backoff.WaitBeforeCallingServerAgain` (or longer if the response carries `Retry-After`).

| Status | Read (`GET`) | Write (`POST`/`PATCH`/`DELETE`) |
|---|---|---|
| `0`, `502`, `503`, `504` | Retried up to 3 times | Not retried (returns `*rpc.Error`) |
| `4xx` (e.g. `404`, `409`) | Not retried | Not retried |

Reads are safe to repeat because `GET` is idempotent (RFC 9110 §9.2.2); offline-capable writes go through `outbox` / `dbsync` with `CallKeyed`.

### Step 1: Mount module operations and call via REST

Mount module operations on any [`router.Router`](https://github.com/webtyp/router) and execute calls using [`rpc.Caller`](caller.go):

```go
package main

import (
	"webtyp.com/crud"
	"webtyp.com/events"
	"webtyp.com/fmt"
	"webtyp.com/model"
	"webtyp.com/router"
	"webtyp.com/router/backend/mock"
	"webtyp.com/rpc"
)

func run(r router.Router, broker events.Publisher, mod crud.Module) error {
	// Mount operations on the router
	if err := rpc.Mount(r, rpc.DefaultPrefix, nil, nil, broker, mod); err != nil {
		return err
	}

	// Client caller sending a Read operation
	caller := rpc.NewCaller("")
	readOp := router.Operation{Module: mod.ModelName(), Entity: "patient", Action: model.Read}
	args := &crud.ReadArgs{Search: "123", Limit: 20}

	caller.Call(readOp, args, nil, func(err error) {
		if err != nil {
			fmt.Println("call failed:", err)
			return
		}
		fmt.Println("call succeeded")
	})
	return nil
}

func main() {
	var r *mock.Router
	_ = r
}
```

### Step 2: Upload a file

The Create of an entity with a file field ([`input.ImageFile`](https://github.com/webtyp/input)) goes through
[`SendFile`](caller.go): the record's fields travel as the query and the raw file as the body
(`application/octet-stream`); the server reads the type from the bytes and answers the stored record. Only a create
sends a file. A screen asks the caller for the capability, so a transport that cannot upload is seen:

```go
func upload(caller router.Caller, photo *Photo, data []byte, done func(error)) {
	sender, ok := caller.(router.FileSender)
	if !ok {
		done(errNoUpload)
		return
	}
	op := router.Operation{Module: "album", Entity: "photo", Action: model.Create}
	sender.SendFile(op, photo, data, photo, done)
	// Queued retry with Idempotency-Key:
	caller.(*rpc.Caller).SendFileKeyed(op, mutationID, "caption=Knee&id=1733.2", data, nil, done) // a queue's upload: sent once
	// A copy that sends one more header with every request (dbsync sends a write's delivery permit with it):
	caller.(*rpc.Caller).WithHeader("Delivery-Permit", permit).CallKeyed(op, mutationID, body, nil, done)
	// The method and path an operation travels on, for a client that signs requests:
	method, path, ok := rpc.Route(op) // POST /api/album/photo
}
```

## Documentation Map

| Order | Document | What question it answers & when to read it |
|---|---|---|
| 1 | [README.md](README.md) | How to mount and call operations over HTTP. |
| 2 | [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Details on REST mapping, `Cache-Control: no-store`, CSRF mitigation, and idempotency rules. |
| 3 | [docs/diagrams/REST_FLOW.md](docs/diagrams/REST_FLOW.md) | Sequence diagram of requests flowing through `requestOf`, router, and guard middleware. |
| 4 | [docs/TESTS.md](docs/TESTS.md) | Inventory of all unit and integration tests and what each verifies. |

## Waiting indicator

`rpc.WatchInFlight(fn)` reports, each time it changes, how many `Caller` requests are waiting (`waits`) and whether a big answer (16 KB or more) is being read right now (`heavy`): reading it blocks the screen, so the indicator must show at once and the page gets one frame to draw it first. The wait ends after the caller's `done` has run, so reading and drawing count as waiting. `nil` removes the watcher. The app layout uses it to show one busy bar for every wait.
