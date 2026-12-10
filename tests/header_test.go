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
