package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

type bodyMode int

const (
	bodyNone bodyMode = iota
	bodyJSON
	bodyRaw
)

// Request is a single-use builder for one HTTP request. It is not safe for
// concurrent use; create one per call with Client.NewRequest.
type Request struct {
	client          *Client
	ctx             context.Context
	method          string
	rawURL          string
	header          http.Header
	query           url.Values
	mode            bodyMode
	jsonBody        any
	rawBody         io.Reader
	autoContentType bool
	err             error
}

// NewRequest returns a builder for one request. The request is sent when Do is
// called. A nil Client yields a non-nil builder whose chain methods are no-ops
// and whose Do returns an error.
func (c *Client) NewRequest(ctx context.Context, method, rawURL string) *Request {
	r := &Request{client: c, ctx: ctx, method: method, rawURL: rawURL}
	if c == nil {
		r.err = errors.New("httpclient: nil client")
		return r
	}
	r.header = make(http.Header)
	r.query = make(url.Values)
	return r
}

// Header sets a request header, replacing any previous value for the same
// key. It is a no-op on a nil Request or an errored builder.
func (r *Request) Header(key, value string) *Request {
	if r == nil || r.err != nil {
		return r
	}
	r.header.Set(key, value)
	if http.CanonicalHeaderKey(key) == "Content-Type" {
		r.autoContentType = false
	}
	return r
}

// Query appends a query parameter, preserving the original URL query. It is a
// no-op on a nil Request or an errored builder.
func (r *Request) Query(key, value string) *Request {
	if r == nil || r.err != nil {
		return r
	}
	r.query.Add(key, value)
	return r
}

// JSON encodes body as JSON and sets Content-Type: application/json. It
// replaces any previously set body. It is a no-op on a nil Request or an
// errored builder.
func (r *Request) JSON(body any) *Request {
	if r == nil || r.err != nil {
		return r
	}
	r.mode = bodyJSON
	r.jsonBody = body
	r.rawBody = nil
	r.header.Set("Content-Type", "application/json")
	r.autoContentType = true
	return r
}

// Body sets a raw request body and does not set Content-Type automatically.
// It replaces any previously set body. It is a no-op on a nil Request or an
// errored builder.
func (r *Request) Body(body io.Reader) *Request {
	if r == nil || r.err != nil {
		return r
	}
	r.mode = bodyRaw
	r.rawBody = body
	r.jsonBody = nil
	if r.autoContentType {
		r.header.Del("Content-Type")
		r.autoContentType = false
	}
	return r
}

// Do sends the request and decodes a 2xx JSON response into result. When
// result is nil the response body is discarded.
func (r *Request) Do(result any) error {
	if r == nil {
		return errors.New("httpclient: nil request")
	}
	if r.err != nil {
		return r.err
	}
	if r.client == nil {
		return errors.New("httpclient: nil client")
	}
	method := r.method
	if method == "" {
		method = http.MethodGet
	}
	u, err := parseAbsoluteURL(r.rawURL)
	if err != nil {
		return fmt.Errorf("httpclient: %s %s: invalid URL: %w", method, invalidURLDisplay, err)
	}
	if len(r.query) > 0 {
		encoded := r.query.Encode()
		if u.RawQuery != "" {
			u.RawQuery += "&" + encoded
		} else {
			u.RawQuery = encoded
		}
	}
	finalURL := u.String()

	var body io.Reader
	switch r.mode {
	case bodyJSON:
		data, err := json.Marshal(r.jsonBody)
		if err != nil {
			return fmt.Errorf("httpclient: marshal %s %s request body: %w", method, displayURL(u), err)
		}
		body = bytes.NewReader(data)
	case bodyRaw:
		body = r.rawBody
	}
	header := r.header
	if header == nil {
		header = make(http.Header)
	}
	return r.client.send(r.ctx, sendSpec{
		method: method,
		rawURL: finalURL,
		header: header,
		body:   body,
		result: result,
	})
}
