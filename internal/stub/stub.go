// Package stub is a recording HTTP backend for tests: it answers each call with the next canned
// response and keeps every request it got, so a test can check what was sent and that nothing was.
package stub

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

type Response struct {
	Status int
	Body   string
}

type Request struct {
	Method string
	Path   string
	Header http.Header
	Body   string
}

type Server struct {
	*httptest.Server
	mu        sync.Mutex
	responses []Response
	requests  []Request
}

// New answers the Nth call with responses[N], repeating the last one past the end.
func New(t *testing.T, responses ...Response) *Server {
	t.Helper()
	s := &Server{responses: responses}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		n := len(s.requests)
		s.requests = append(s.requests, Request{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), Body: string(body)})
		resp := Response{Status: 500, Body: "no canned response"}
		if len(s.responses) > 0 {
			resp = s.responses[min(n, len(s.responses)-1)]
		}
		s.mu.Unlock()
		w.WriteHeader(resp.Status)
		io.WriteString(w, resp.Body)
	}))
	t.Cleanup(s.Close)
	return s
}

// OK is a 200 with body.
func OK(body string) Response { return Response{Status: 200, Body: body} }

func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request{}, s.requests...)
}

// Last is the most recent request; it fails the test when there was none.
func (s *Server) Last(t *testing.T) Request {
	t.Helper()
	reqs := s.Requests()
	if len(reqs) == 0 {
		t.Fatal("no request reached the stub")
	}
	return reqs[len(reqs)-1]
}

// ClosedURL is the URL of a server that has stopped, so connecting to it is refused at once.
func ClosedURL(t *testing.T) string {
	t.Helper()
	s := httptest.NewServer(http.NotFoundHandler())
	url := s.URL
	s.Close()
	return url
}
