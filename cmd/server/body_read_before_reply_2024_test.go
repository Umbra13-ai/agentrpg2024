package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// countingBody records how much of it was read, and whether that happened before the reply started.
type countingBody struct {
	io.Reader
	read int
}

func (c *countingBody) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.read += n
	return n, err
}
func (c *countingBody) Close() error { return nil }

// replyRecorder notes how much of the body had been read when the reply's header went out.
type replyRecorder struct {
	*httptest.ResponseRecorder
	body        *countingBody
	readAtReply int
}

func (r *replyRecorder) WriteHeader(code int) {
	r.readAtReply = r.body.read
	r.ResponseRecorder.WriteHeader(code)
}

// A reply sent before the handler read the body (a refusal) still reads the body first, so a Connection: close client is
// not reset; a body over the path's cap is left unread (it is refused 413, unread).
func TestBodyReadBeforeReply(t *testing.T) {
	refuse := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }
	for _, c := range []struct {
		name     string
		path     string
		size     int
		length   int64
		wantRead int
	}{
		{"a small body refused unread", "/api/campaigns/1/gm-takeover/vote", 2048, 2048, 2048},
		{"a body of unknown length", "/api/action", 5000, -1, 5000},
		{"a body over the cap", "/api/action", 10, maxRequestBody + 1, 0},
	} {
		body := &countingBody{Reader: strings.NewReader(strings.Repeat("x", c.size))}
		req := httptest.NewRequest(http.MethodPost, c.path, nil)
		req.Body, req.ContentLength, req.Close = body, c.length, true
		rec := &replyRecorder{ResponseRecorder: httptest.NewRecorder(), body: body}
		var w http.ResponseWriter = &bodyReadBeforeReply{ResponseWriter: rec, r: req}
		refuse(w, req)
		if rec.readAtReply != c.wantRead {
			t.Errorf("%s: %d bytes read when the reply started, want %d", c.name, rec.readAtReply, c.wantRead)
		}
	}
}
