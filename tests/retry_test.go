package rpc_test

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"webtyp.com/model"
	"webtyp.com/router"
	"webtyp.com/rpc"
)

func TestCaller_ReadRetriesUntilAnswer(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("{}"))
	}))
	defer srv.Close()

	c := rpc.NewCaller(srv.URL)
	done := make(chan error, 1)
	c.Call(router.Operation{Module: "album", Entity: "photo", Action: model.Read}, nil, nil, func(err error) {
		done <- err
	})
	if err := <-done; err != nil {
		t.Fatalf("Call(Read): %v", err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("calls = %d, want 3", got)
	}
}

func TestCaller_ReadGivesUpAfterThreeRetries(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := rpc.NewCaller(srv.URL)
	done := make(chan error, 1)
	c.Call(router.Operation{Module: "album", Entity: "photo", Action: model.Read}, nil, nil, func(err error) {
		done <- err
	})
	err := <-done
	e, ok := err.(*rpc.Error)
	if !ok || e.Status != http.StatusServiceUnavailable {
		t.Fatalf("err = %v, want *rpc.Error with Status 503", err)
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("calls = %d, want 4", got)
	}
}

func TestCaller_WriteNeverRetries(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := rpc.NewCaller(srv.URL)
	done := make(chan error, 1)
	c.Call(router.Operation{Module: "album", Entity: "photo", Action: model.Create}, nil, nil, func(err error) {
		done <- err
	})
	err := <-done
	e, ok := err.(*rpc.Error)
	if !ok || e.Status != http.StatusServiceUnavailable {
		t.Fatalf("err = %v, want *rpc.Error with Status 503", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
}

func TestCaller_ReadDoesNotRetryRefusal(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	c := rpc.NewCaller(srv.URL)
	done := make(chan error, 1)
	c.Call(router.Operation{Module: "album", Entity: "photo", Action: model.Read}, nil, nil, func(err error) {
		done <- err
	})
	err := <-done
	e, ok := err.(*rpc.Error)
	if !ok || e.Status != http.StatusNotFound {
		t.Fatalf("err = %v, want *rpc.Error with Status 404", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
}

func TestCaller_ReadHonoursRetryAfter(t *testing.T) {
	var times []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		times = append(times, time.Now())
		if len(times) == 1 {
			w.Header().Set(router.HeaderRetryAfter, "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("{}"))
	}))
	defer srv.Close()

	c := rpc.NewCaller(srv.URL)
	done := make(chan error, 1)
	c.Call(router.Operation{Module: "album", Entity: "photo", Action: model.Read}, nil, nil, func(err error) {
		done <- err
	})
	if err := <-done; err != nil {
		t.Fatalf("Call(Read): %v", err)
	}
	if len(times) != 2 {
		t.Fatalf("requests = %d, want 2", len(times))
	}
	if elapsed := times[1].Sub(times[0]); elapsed < 950*time.Millisecond {
		t.Fatalf("second request arrived after %v, want >= 1s", elapsed)
	}
}
