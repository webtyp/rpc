package rpc

import (
	"webtyp.com/backoff"
	"webtyp.com/fetch"
	. "webtyp.com/fmt"
	"webtyp.com/json"
	"webtyp.com/model"
	"webtyp.com/router"
	"webtyp.com/time"
)

const (
	msgKeyRequired     = "rpc: idempotency key is required"
	msgKeyedRead       = "rpc: a read has no idempotency key; use Call"
	msgBadOp           = "rpc: invalid operation: "
	msgFileNeedsCreate = "rpc: a file is sent only with a create operation"
)

// Caller sends operations over HTTP. It implements router.Caller.
type Caller struct {
	origin  string
	headers []header // sent with every request (WithHeader)
}

// header is one request header WithHeader adds.
type header struct{ name, value string }

// NewCaller returns a Caller for origin ("" = the page's own origin). Uses DefaultPrefix.
func NewCaller(origin string) *Caller {
	return &Caller{origin: origin}
}

// Origin returns the origin given to NewCaller.
func (c *Caller) Origin() string { return c.origin }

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

// Dispatch is Call without a result: fire and forget.
func (c *Caller) Dispatch(op router.Operation, args model.Encodable) {
	c.Call(op, args, nil, nil)
}

// Call sends the operation as its REST request (see requestOf) and decodes a 2xx answer into into. A Read travels in the query,
// the other actions as a JSON body. Any other outcome reaches done as an *Error.
func (c *Caller) Call(op router.Operation, args model.Encodable, into model.Decodable, done func(err error)) {
	method, path, ok := requestOf(DefaultPrefix, op)
	if !ok {
		c.fail(done, msgBadOp+op.String())
		return
	}
	if !hasBody(method) { // GET: the arguments are the query
		query := ""
		if args != nil && !args.IsNil() {
			q, err := router.EncodeQuery(args)
			if err != nil {
				c.fail(done, err.Error())
				return
			}
			query = q
		}
		c.sendReadWithRetries(c.origin+path, query, into, done, 0)
		return
	}
	var body []byte
	if args == nil || args.IsNil() {
		body = []byte("{}")
	} else if err := json.Encode(args, &body); err != nil {
		c.fail(done, err.Error())
		return
	}
	c.send(method, c.origin+path, "", "", body, into, done)
}

// CallKeyed is Call with the request header router.HeaderIdempotencyKey set to key, so a server running the idempotency middleware
// answers a repeated send once. A read has no key (it is safe to repeat): CallKeyed refuses it. key == "" → done receives an *Error
// with Status 0 and nothing is sent. body is the operation's args already encoded as JSON (as a queue stores them); empty sends "{}".
func (c *Caller) CallKeyed(op router.Operation, key string, body []byte, into model.Decodable, done func(err error)) {
	method, path, ok := requestOf(DefaultPrefix, op)
	if !ok {
		c.fail(done, msgBadOp+op.String())
		return
	}
	if !hasBody(method) {
		c.fail(done, msgKeyedRead)
		return
	}
	if key == "" {
		c.fail(done, msgKeyRequired)
		return
	}
	if len(body) == 0 {
		body = []byte("{}")
	}
	c.send(method, c.origin+path, "", key, body, into, done)
}

// SendFile uploads a file: the Create of an entity with a file field. It sends POST <prefix>/<module>/<entity> with
// the record's fields as the query and the raw file as the body (application/octet-stream), and decodes the stored
// record into into. Any other action than Create reaches done as an *Error with Status 0 and nothing is sent.
//
//	caller.SendFile(router.Operation{Module: "clinical_encounter", Entity: "visit_photo", Action: model.Create}, &photo, data, &photo, done)
func (c *Caller) SendFile(op router.Operation, fields model.Encodable, file []byte, into model.Decodable, done func(err error)) {
	query := ""
	if fields != nil && !fields.IsNil() {
		q, err := router.EncodeQuery(fields)
		if err != nil {
			c.fail(done, err.Error())
			return
		}
		query = q
	}
	c.sendFile(op, "", query, file, into, done)
}

// SendFileKeyed is SendFile for a queue: the record's fields arrive already encoded as a query (as the queue stored
// them) and the request carries router.HeaderIdempotencyKey = key, so a server running the idempotency middleware
// stores a resent file once. key == "" reaches done as an *Error with Status 0 and nothing is sent.
//
//	caller.SendFileKeyed(op, mutationID, "caption=Knee&id=1733.2", data, nil, done)
func (c *Caller) SendFileKeyed(op router.Operation, key, query string, file []byte, into model.Decodable, done func(err error)) {
	if key == "" {
		c.fail(done, msgKeyRequired)
		return
	}
	c.sendFile(op, key, query, file, into, done)
}

func (c *Caller) sendFile(op router.Operation, key, query string, file []byte, into model.Decodable, done func(err error)) {
	method, path, ok := requestOf(DefaultPrefix, op)
	if !ok {
		c.fail(done, msgBadOp+op.String())
		return
	}
	if method != methodPost {
		c.fail(done, msgFileNeedsCreate)
		return
	}
	url := c.origin + path
	if query != "" {
		url += "?" + query
	}
	req := c.dress(fetch.Post(url).ContentTypeBinary().Body(file))
	if key != "" {
		req.Header(router.HeaderIdempotencyKey, key)
	}
	req.Send(c.answer(sent(), into, done))
}

func (c *Caller) fail(done func(err error), text string) {
	if done != nil {
		done(&Error{Status: 0, Body: text})
	}
}

func (c *Caller) send(method, url, query, key string, body []byte, into model.Decodable, done func(err error)) {
	if query != "" {
		url += "?" + query
	}
	var req *fetch.Request
	switch method {
	case methodGet:
		req = fetch.Get(url)
	case methodPost:
		req = fetch.Post(url)
	case methodPatch:
		req = fetch.Patch(url)
	default:
		req = fetch.Delete(url)
	}
	c.dress(req)
	if key != "" {
		req.Header(router.HeaderIdempotencyKey, key)
	}
	if hasBody(method) {
		req = req.ContentTypeJSON().Body(body)
	}
	req.Send(c.answer(sent(), into, done))
}

const maxReadRetries = 3 // a read that got no answer, or 502/503/504, is sent again up to 3 times (D23)

// retryAfterSeconds reads a Retry-After given in seconds; anything else (empty, a date) is 0.
func retryAfterSeconds(header string) int {
	n, err := Convert(header).Int()
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// waitBeforeReadRetry is the framework's one wait towards the server (D26), never shorter than what the server
// asked for with Retry-After.
func waitBeforeReadRetry(failures int64, e *Error) time.Duration {
	wait := backoff.WaitBeforeCallingServerAgain(failures)
	if asked := time.Duration(e.RetryAfterSeconds) * time.Second; asked > wait {
		return asked
	}
	return wait
}

func serverDidNotAnswer(status int) bool {
	return status == 0 || status == 502 || status == 503 || status == 504
}

// sendReadWithRetries is send for a GET that tries again (maxReadRetries) while the server does not answer.
func (c *Caller) sendReadWithRetries(url, query string, into model.Decodable, done func(err error), failures int64) {
	c.send(methodGet, url, query, "", nil, into, func(err error) {
		if e, ok := err.(*Error); ok && failures < maxReadRetries && serverDidNotAnswer(e.Status) {
			time.AfterFunc(int(waitBeforeReadRetry(failures+1, e)/time.Millisecond), func() {
				c.sendReadWithRetries(url, query, into, done, failures+1)
			})
			return
		}
		if done != nil {
			done(err)
		}
	})
}

// answer turns the response into the outcome done receives: a 2xx decoded into into, anything else an *Error.
func (c *Caller) answer(answered func(), into model.Decodable, done func(err error)) func(resp *fetch.Response, err error) {
	return func(resp *fetch.Response, err error) {
		if done != nil && err == nil && len(resp.Body()) >= heavyBytes {
			// Reading a big answer blocks the screen for as long as it takes: say so, and give the page one frame to
			// draw the busy bar before it blocks (the bar keeps sweeping while the thread is busy).
			finished := working()
			time.AfterFunc(yieldMs, func() {
				c.deliver(resp, err, into, done)
				finished()
				answered()
			})
			return
		}
		c.deliver(resp, err, into, done)
		answered()
	}
}

// deliver hands done the outcome of the response: a 2xx decoded into into, anything else an *Error.
func (c *Caller) deliver(resp *fetch.Response, err error, into model.Decodable, done func(err error)) {
	if done == nil {
		return
	}
	if err != nil {
		done(&Error{Status: 0, Body: err.Error()})
		return
	}
	if resp.Status < 200 || resp.Status > 299 {
		errResp := &Error{
			Status:            resp.Status,
			Body:              resp.Text(),
			Challenge:         resp.GetHeader(router.HeaderWWWAuthenticate),
			RetryAfterSeconds: retryAfterSeconds(resp.GetHeader(router.HeaderRetryAfter)),
		}
		if len(errResp.Body) > 0 && errResp.Body[0] == '{' {
			var p router.Problem
			if decodeErr := json.Decode(errResp.Body, &p); decodeErr == nil {
				errResp.Detail = p.Detail
				errResp.Field = p.Field
			}
		}
		done(errResp)
		return
	}
	if into != nil {
		if respText := resp.Text(); len(respText) > 0 {
			done(json.Decode(respText, into))
			return
		}
	}
	done(nil)
}

// FetchFile downloads the file of the record id: GET <prefix>/<module>/<entity>?id=<id> on the entity's file operation
// (crud mounts it as "<entity>_file"). done receives the raw bytes and the Content-Type; any other outcome an *Error.
//
//	caller.FetchFile(router.Operation{Module: "clinical_encounter", Entity: "attachment_file", Action: model.Read}, id, done)
func (c *Caller) FetchFile(op router.Operation, id string, done func(file []byte, mime string, err error)) {
	method, path, ok := requestOf(DefaultPrefix, op)
	if !ok || method != methodGet {
		done(nil, "", &Error{Status: 0, Body: msgBadOp + op.String()})
		return
	}
	c.dress(fetch.Get(c.origin + path + "?id=" + router.QueryEscape(id))).Send(func(resp *fetch.Response, err error) {
		if err != nil {
			done(nil, "", &Error{Status: 0, Body: err.Error()})
			return
		}
		if resp.Status < 200 || resp.Status > 299 {
			done(nil, "", &Error{
				Status:    resp.Status,
				Body:      resp.Text(),
				Challenge: resp.GetHeader(router.HeaderWWWAuthenticate),
			})
			return
		}
		done(resp.Body(), resp.GetHeader(router.HeaderContentType), nil)
	})
}

var _ router.Caller = (*Caller)(nil)
var _ router.FileSender = (*Caller)(nil)
var _ router.FileFetcher = (*Caller)(nil)
