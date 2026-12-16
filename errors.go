package rpc

import (
	"webtyp.com/fmt"
	"webtyp.com/model"
	"webtyp.com/router"
)

// Error is what Call reports when the server answers outside 2xx, or when the request never
// got an answer (Status 0). Callers that must tell "refused" (4xx) from "try later" (0, 5xx)
// assert it: if e, ok := err.(*rpc.Error); ok { ... }.
type Error struct {
	Status            int    // HTTP status; 0 = network failure, no answer
	Body              string // response body as text (the handler's message), or the network error text
	Detail            string // the problem's detail, when the server sent one
	Field             string // the field that failed, "" when none
	Challenge         string // WWW-Authenticate header sent with 401, "" when none
	RetryAfterSeconds int    // the server's Retry-After on a busy answer (503); 0 when absent
}

func (e *Error) Error() string {
	if e.Status == 0 {
		return fmt.Sprintf("rpc: no response: %s", e.Body)
	}
	if e.Detail != "" {
		return fmt.Sprintf("rpc: %d %s", e.Status, e.Detail)
	}
	return fmt.Sprintf("rpc: %d %s", e.Status, e.Body)
}

// Message returns the server's domain detail without the transport prefix
// ("rpc: 409 "), falling back to Body when Detail is empty. UI layers translate
// this string before showing it to the user.
func (e *Error) Message() string {
	if e.Detail != "" {
		return e.Detail
	}
	return e.Body
}

// Kind lets model.KindOf answer in the browser what it answers on the server: the
// status the server chose tells the kind (no answer at all is internal).
func (e *Error) Kind() model.ErrorKind { return router.KindOfStatus(e.Status) }

// FailedField lets model.FieldOf name the field the server said failed.
func (e *Error) FailedField() string { return e.Field }
