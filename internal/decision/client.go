// Package decision sends typed questions (noul / choice / score) about a state to a model backend
// and returns its answers in the System One response shape.
package decision

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jtsternberg/decide/internal/ojson"
)

const (
	BackendAuto      = "auto"
	BackendClaude    = "claude"
	BackendClaudeAPI = "claude-api"
	BackendClaudeCLI = "claude-cli"
	BackendTypesafe  = "typesafe"
	BackendOllama    = "ollama"
	DefaultBackend   = BackendAuto

	TypesafeURL     = "https://api.typesafe.ai/v1/systemone"
	TypesafeModel   = "jev-latest"
	TypesafeKeyName = "TYPESAFE_API_KEY"

	OllamaURL   = "http://localhost:11434/v1"
	OllamaModel = "tev1:4b"
)

// Backends lists every name --backend and DECIDE_BACKEND accept. The claude ones are accepted so a
// caller written for them gets a clear "not built yet" failure, not a usage error.
var Backends = []string{BackendAuto, BackendClaude, BackendClaudeAPI, BackendClaudeCLI, BackendTypesafe, BackendOllama}

// A local model re-reads the prompt once per question, so it takes far longer than a hosted API.
var defaultTimeouts = map[string]time.Duration{BackendTypesafe: 20 * time.Second, BackendOllama: 120 * time.Second}

// Fractions of the longest state string's original length tried after a context-length rejection.
var truncationSteps = []float64{0.75, 0.5, 0.25}

// An answers body is a few KiB; anything past this is a misbehaving server, not an answer.
const maxResponseBytes = 8 << 20

// How long auto waits for Ollama to answer before calling it unreachable.
const ollamaProbeTimeout = 2 * time.Second

func isBackend(name string) bool {
	for _, b := range Backends {
		if b == name {
			return true
		}
	}
	return false
}

// Settings is the configured choice before auto is resolved: resolving auto may probe Ollama,
// which must not happen for a request that is about to be rejected.
type Settings struct {
	backend     string
	model       string // "" = the backend's default
	timeout     time.Duration
	ollamaBase  string
	key         string
	typesafeURL string
}

// Configure applies each argument over its env default (DECIDE_BACKEND, DECIDE_MODEL,
// DECIDE_OLLAMA_URL); "" and 0 mean unset. An unknown backend is a UsageError.
func Configure(getenv func(string) string, backend, model string, timeout time.Duration) (*Settings, error) {
	fromEnv := func(name string) string { return strings.TrimSpace(getenv(name)) }
	if backend == "" {
		backend = fromEnv("DECIDE_BACKEND")
	}
	if backend == "" {
		backend = DefaultBackend
	}
	backend = strings.ToLower(backend)
	if !isBackend(backend) {
		return nil, usage(fmt.Sprintf("unknown backend '%s' (DECIDE_BACKEND / --backend): use %s", backend, strings.Join(Backends, ", ")))
	}
	if model == "" {
		model = fromEnv("DECIDE_MODEL")
	}
	base := fromEnv("DECIDE_OLLAMA_URL")
	if base == "" {
		base = OllamaURL
	}
	return &Settings{
		backend:     backend,
		model:       model,
		timeout:     timeout,
		ollamaBase:  strings.TrimRight(base, "/"),
		key:         strings.TrimSpace(getenv(TypesafeKeyName)),
		typesafeURL: TypesafeURL,
	}, nil
}

// WithTypesafeURL points the typesafe backend somewhere else; tests use it for a stub server.
func (s *Settings) WithTypesafeURL(url string) *Settings {
	cp := *s
	cp.typesafeURL = url
	return &cp
}

// Client is a resolved backend, ready to ask.
type Client struct {
	backend string
	model   string
	timeout time.Duration
	url     string
	key     string // "" on ollama, which takes none
	note    string
	http    *http.Client
}

// Resolve picks the concrete backend. auto takes typesafe when TYPESAFE_API_KEY is set, else
// ollama when it answers, else fails; the claude backends fail as not built yet.
func (s *Settings) Resolve() (*Client, error) {
	backend, note := s.backend, ""
	switch backend {
	case BackendClaude, BackendClaudeAPI, BackendClaudeCLI:
		return nil, failure(fmt.Sprintf("the %s backend is not built yet in this version of decide: use --backend=typesafe or --backend=ollama", backend))
	case BackendAuto:
		if s.key != "" {
			backend, note = BackendTypesafe, "auto → typesafe ("+TypesafeKeyName+" is set in the environment)"
		} else if err := probe(s.ollamaBase); err == nil {
			backend, note = BackendOllama, fmt.Sprintf("auto → ollama (no %s in the environment; Ollama answered at %s)", TypesafeKeyName, s.ollamaBase)
		} else {
			return nil, failure(fmt.Sprintf("auto found no backend: %s is not set in the environment and Ollama did not answer at %s (%v); set the key, start Ollama, or pass --backend", TypesafeKeyName, s.ollamaBase, err))
		}
	}

	c := &Client{backend: backend, model: s.model, timeout: s.timeout, note: note}
	if c.timeout == 0 {
		c.timeout = defaultTimeouts[backend]
	}
	switch backend {
	case BackendTypesafe:
		c.url, c.key = s.typesafeURL, s.key
		if c.model == "" {
			c.model = TypesafeModel
		}
	case BackendOllama:
		c.url = s.ollamaBase + "/systemone"
		if c.model == "" {
			c.model = OllamaModel
		}
	}
	c.http = &http.Client{
		Timeout: c.timeout,
		// Like curl without --location: a redirect is an answer to report, never a hop to send the key along.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return c, nil
}

// probe reports whether anything answers HTTP at the Ollama base URL; any status counts.
func probe(base string) error {
	ctx, cancel := context.WithTimeout(context.Background(), ollamaProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (c *Client) Backend() string        { return c.backend }
func (c *Client) Model() string          { return c.model }
func (c *Client) Timeout() time.Duration { return c.timeout }
func (c *Client) URL() string            { return c.url }

// SelectionNote says which backend auto resolved to, and why; "" when a backend was named.
func (c *Client) SelectionNote() string { return c.note }

func (c *Client) service() string {
	if c.backend == BackendOllama {
		return "Ollama"
	}
	return "TypeSafe"
}

// AskJSON sends the request (a model is added when it names none) and returns the API's response
// body byte-for-byte. A context-length rejection cuts the state's longest string to 75%, 50%, then
// 25% of its length and retries; a response that needed a cut starts with "truncated": true.
// request is not modified.
func (c *Client) AskJSON(request *ojson.Value) ([]byte, error) {
	if err := Validate(request); err != nil {
		return nil, err
	}
	req := *request
	req.Members = append([]ojson.Member{}, request.Members...)
	if m := req.Get("model"); m == nil || m.Kind == ojson.Null {
		req.Set("model", ojson.NewString(c.model))
	}
	if c.backend == BackendTypesafe && c.key == "" {
		return nil, failure(fmt.Sprintf("No %s key: set %s in the environment", c.service(), TypesafeKeyName))
	}

	original := req.Get("state")
	path, longest, hasString := original.LongestString()
	var lastFailure error
	for n, fraction := range append([]float64{1}, truncationSteps...) {
		if n > 0 {
			req.Set("state", original.WithString(path, ojson.CutRunes(longest, int(float64(utf8.RuneCountInString(longest))*fraction))))
		}
		body, tooLong, err := c.attempt(req.Encode(), n > 0)
		if err == nil {
			return body, nil
		}
		lastFailure = err
		if !hasString || !tooLong {
			break
		}
	}
	return nil, lastFailure
}

// attempt is one POST. tooLong reports a context-length rejection worth retrying with a shorter state.
func (c *Client) attempt(payload []byte, cut bool) (body []byte, tooLong bool, err error) {
	status, body, err := c.post(payload)
	if err != nil {
		return nil, false, err
	}
	if status >= 200 && status < 300 {
		if err := c.checked(body); err != nil {
			return nil, false, err
		}
		if cut {
			body = append([]byte(`{"truncated":true,`), bytes.TrimLeft(body, " \t\n\r\x00\x0B")[1:]...)
		}
		return body, false, nil
	}
	return nil, isContextLength(status, body), failure(fmt.Sprintf("HTTP %d from %s: %s", status, c.service(), c.excerpt(body, 500)))
}

func (c *Client) post(payload []byte) (int, []byte, error) {
	req, err := http.NewRequest(http.MethodPost, c.url, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, failure(c.redact(fmt.Sprintf("bad %s URL: %v", c.service(), err)))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var timeout interface{ Timeout() bool }
		if errors.As(err, &timeout) && timeout.Timeout() {
			return 0, nil, failure(c.redact(fmt.Sprintf("%s timed out after %s: %v", c.service(), c.timeout, err)))
		}
		return 0, nil, failure(c.redact(fmt.Sprintf("%s request failed: %v", c.service(), err)))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return 0, nil, failure(c.redact(fmt.Sprintf("reading the %s response failed: %v", c.service(), err)))
	}
	if len(body) > maxResponseBytes {
		return 0, nil, failure(fmt.Sprintf("%s response too large: over %d MiB (HTTP %d)", c.service(), maxResponseBytes>>20, resp.StatusCode))
	}
	return resp.StatusCode, body, nil
}

func (c *Client) checked(body []byte) error {
	v, err := ojson.Parse(body)
	if err == nil {
		if a := v.Get("answers"); a != nil && (a.Kind == ojson.Object || a.Kind == ojson.Array) {
			return nil
		}
	}
	return failure(fmt.Sprintf("%s returned no answers: %s", c.service(), c.excerpt(body, 200)))
}

var contextLengthPattern = regexp.MustCompile(`(?i)context|length|tokens?\b|truncat|exceed`)

func isContextLength(status int, body []byte) bool {
	return (status == 400 || status == 413) && contextLengthPattern.Match(body)
}

// excerpt redacts before it cuts, so a key straddling the cut leaves no prefix behind.
func (c *Client) excerpt(body []byte, n int) string {
	return ojson.CutRunes(c.redact(strings.Trim(string(body), " \t\n\r\x00\x0B")), n)
}

func (c *Client) redact(s string) string {
	if c.key == "" {
		return s
	}
	return strings.ReplaceAll(s, c.key, "[redacted]")
}
