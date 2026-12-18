package rpc_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"webtyp.com/model"
	"webtyp.com/router"
	"webtyp.com/rpc"
)

// A request counts as waiting from the moment it leaves until its answer arrives, answered or failed.
func TestWatchInFlightFollowsTheRequests(t *testing.T) {
	for name, status := range map[string]int{"success": http.StatusOK, "failure": http.StatusInternalServerError} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var seen []int
			rpc.WatchInFlight(func(n int, _ bool) {
				mu.Lock()
				defer mu.Unlock()
				seen = append(seen, n)
			})
			defer rpc.WatchInFlight(nil)

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
			}))
			defer srv.Close()

			got := make(chan struct{})
			rpc.NewCaller(srv.URL).Call(router.Operation{Module: "album", Entity: "photo", Action: model.Read}, nil, nil, func(error) { close(got) })
			<-got
			time.Sleep(50 * time.Millisecond) // the closing report comes right after done
			mu.Lock()
			defer mu.Unlock()

			if len(seen) != 2 || seen[0] != 1 || seen[1] != 0 {
				t.Fatalf("watcher saw %v, want [1 0]", seen)
			}
		})
	}
}

// A big answer is reported as heavy while it is read, and that reading counts as part of the wait: the count only
// drops after done has run.
func TestWatchInFlightMarksBigAnswersAsHeavy(t *testing.T) {
	type seen struct {
		waits int
		heavy bool
	}
	var mu sync.Mutex
	var log []seen
	rpc.WatchInFlight(func(n int, heavy bool) {
		mu.Lock()
		defer mu.Unlock()
		log = append(log, seen{n, heavy})
	})
	defer rpc.WatchInFlight(nil)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[" + strings.Repeat(" ", 20<<10) + "]"))
	}))
	defer srv.Close()

	var reportsInsideDone int
	got := make(chan struct{})
	var list publicRecList
	rpc.NewCaller(srv.URL).Call(router.Operation{Module: "album", Entity: "photo", Action: model.Read}, nil, &list, func(error) {
		mu.Lock()
		reportsInsideDone = len(log)
		mu.Unlock()
		close(got)
	})
	<-got
	time.Sleep(50 * time.Millisecond) // the closing reports come right after done
	mu.Lock()
	defer mu.Unlock()

	if reportsInsideDone != 2 || log[1] != (seen{1, true}) {
		t.Fatalf("done must run while the answer is still counted as heavy, saw %d reports: %v", reportsInsideDone, log)
	}
	want := []seen{{1, false}, {1, true}, {1, false}, {0, false}}
	if len(log) != len(want) {
		t.Fatalf("reports = %v, want %v", log, want)
	}
	for i, w := range want {
		if log[i] != w {
			t.Fatalf("report %d = %v, want %v (all: %v)", i, log[i], w, log)
		}
	}
}
