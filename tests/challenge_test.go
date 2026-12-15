package rpc_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"webtyp.com/model"
	"webtyp.com/router"
	"webtyp.com/rpc"
)

func TestCaller_CapturesWWWAuthenticateChallenge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(router.HeaderWWWAuthenticate, router.ChallengeMFARequired)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	caller := rpc.NewCaller(srv.URL)
	done := make(chan error, 1)
	caller.Call(router.Operation{Module: "access", Entity: "assignment", Action: model.Read}, nil, nil, func(err error) {
		done <- err
	})
	err := <-done
	rpcErr, ok := err.(*rpc.Error)
	if !ok {
		t.Fatalf("expected *rpc.Error, got %T (%v)", err, err)
	}
	if rpcErr.Status != http.StatusUnauthorized {
		t.Fatalf("Status = %d, want %d", rpcErr.Status, http.StatusUnauthorized)
	}
	if rpcErr.Challenge != router.ChallengeMFARequired {
		t.Fatalf("Challenge = %q, want %q", rpcErr.Challenge, router.ChallengeMFARequired)
	}
}
