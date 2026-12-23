package csrf

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"

	"github.com/yekern/gin-simple-framework/web"
)

const (
	tokenContextKey = "csrf.token"
	tokenBytes      = 32
	maxFormBody     = 1 << 20
)

var randomRead = rand.Read

func generateToken() (string, error) {
	var b [tokenBytes]byte
	if _, err := randomRead(b[:]); err != nil {
		return "", fmt.Errorf("csrf: generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func isSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

// isToken reports whether s is non-empty and made only of HTTP token
// characters (RFC 7230), which covers cookie names and header field names.
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		default:
			return false
		}
	}
	return true
}

func tokensEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// requestTokenMatches checks the accepted token sources in order: raw token
// header, signed cookie header, then the form field for form submissions.
func (p *Protector) requestTokenMatches(c *web.Context, rawToken, cookieValue string) bool {
	if value := c.GetHeader(p.opts.Header); value != "" {
		return tokensEqual(value, rawToken)
	}
	if value := c.GetHeader(p.opts.CookieHeader); value != "" {
		return tokensEqual(value, cookieValue)
	}
	formToken := p.formToken(c)
	return formToken != "" && tokensEqual(formToken, rawToken)
}

func (p *Protector) formToken(c *web.Context) string {
	if c == nil || c.Request == nil || c.Request.Body == nil {
		return ""
	}
	mediaType, params, err := mime.ParseMediaType(c.Request.Header.Get("Content-Type"))
	if err != nil {
		return ""
	}
	switch mediaType {
	case "application/x-www-form-urlencoded":
		body, ok := readFormBody(c.Request)
		if !ok {
			return ""
		}
		values, err := url.ParseQuery(string(body))
		if err != nil {
			return ""
		}
		return values.Get(p.opts.Field)
	case "multipart/form-data":
		boundary := params["boundary"]
		if boundary == "" {
			return ""
		}
		body, ok := readFormBody(c.Request)
		if !ok {
			return ""
		}
		return multipartField(body, boundary, p.opts.Field)
	default:
		return ""
	}
}

// readFormBody buffers at most maxFormBody bytes and restores the request body
// before returning. Bodies over the limit are left untouched or restored via a
// prefix reader so handlers still see the full original body.
func readFormBody(req *http.Request) ([]byte, bool) {
	if req.ContentLength > maxFormBody {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, maxFormBody+1))
	if err != nil || len(body) > maxFormBody {
		original := req.Body
		req.Body = &restoredBody{
			Reader: io.MultiReader(bytes.NewReader(body), original),
			Closer: original,
		}
		return nil, false
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	return body, true
}

type restoredBody struct {
	io.Reader
	io.Closer
}

func multipartField(body []byte, boundary, field string) string {
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	for {
		part, err := reader.NextPart()
		if err != nil {
			return ""
		}
		if part.FormName() == field && part.FileName() == "" {
			value, err := io.ReadAll(part)
			_ = part.Close()
			if err != nil {
				return ""
			}
			return string(value)
		}
		_ = part.Close()
	}
}
