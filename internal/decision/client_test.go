package decision

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jtsternberg/decide/internal/ojson"
	"github.com/jtsternberg/decide/internal/stub"
)

const testKey = "test-key-not-real-5d2c8e"

const okBody = `{"model":"jev-test","answers":{"q":{"type":"noul","noul":0.9}},"usage":{"input_tokens":10,"output_tokens":2}}`

func envOf(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

func parse(t *testing.T, s string) *ojson.Value {
	t.Helper()
	v, err := ojson.Parse([]byte(s))
	if err != nil {
		t.Fatalf("parse %s: %v", s, err)
	}
	return v
}

func request(t *testing.T) *ojson.Value {
	return parse(t, `{"state":"She wrote \"done\" \\ twice","questions":{"q":{"type":"noul","instructions":"Is it finished?"}}}`)
}

type setup struct {
	env     map[string]string
	backend string
	model   string
	timeout time.Duration
}

// client points typesafe at srv, and ollama too unless DECIDE_OLLAMA_URL is already set.
func client(t *testing.T, srv *stub.Server, s setup) *Client {
	t.Helper()
	env := map[string]string{}
	for k, v := range s.env {
		env[k] = v
	}
	if _, set := env["DECIDE_OLLAMA_URL"]; !set && srv != nil {
		env["DECIDE_OLLAMA_URL"] = srv.URL + "/v1"
	}
	settings, err := Configure(envOf(env), s.backend, s.model, s.timeout)
	if err != nil {
		t.Fatal(err)
	}
	if srv != nil {
		settings = settings.WithTypesafeURL(srv.URL + "/v1/systemone")
	}
	c, err := settings.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func sent(t *testing.T, r stub.Request) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(r.Body), &body); err != nil {
		t.Fatalf("sent body %q: %v", r.Body, err)
	}
	return body
}

func wantFailure(t *testing.T, err error, pattern string) {
	t.Helper()
	var f *Failure
	if !errors.As(err, &f) {
		t.Fatalf("err = %v, want a Failure", err)
	}
	if !regexp.MustCompile(pattern).MatchString(err.Error()) {
		t.Fatalf("err %q does not match %s", err, pattern)
	}
}

func TestTypesafeKeyRidesTheAuthorizationHeader(t *testing.T) {
	srv := stub.New(t, stub.OK(okBody))
	c := client(t, srv, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: "typesafe", timeout: 7 * time.Second})

	body, err := c.AskJSON(request(t))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != okBody {
		t.Fatalf("body = %s", body)
	}
	r := srv.Last(t)
	if got := r.Header.Get("Authorization"); got != "Bearer "+testKey {
		t.Fatalf("Authorization = %q", got)
	}
	if r.Method != "POST" || r.Path != "/v1/systemone" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "application/json" {
		t.Fatalf("request = %s %s %v", r.Method, r.Path, r.Header)
	}
	if strings.Contains(r.Body, testKey) {
		t.Fatal("the key leaked into the body")
	}
	if c.Timeout() != 7*time.Second {
		t.Fatalf("timeout = %s", c.Timeout())
	}
}

func TestDefaultEndpoints(t *testing.T) {
	if TypesafeURL != "https://api.typesafe.ai/v1/systemone" {
		t.Fatalf("TypesafeURL = %s", TypesafeURL)
	}
	c := client(t, nil, setup{backend: "ollama"})
	if c.URL() != "http://localhost:11434/v1/systemone" {
		t.Fatalf("ollama URL = %s", c.URL())
	}
}

func TestBodyKeepsTheStateAndDefaultsTheModel(t *testing.T) {
	srv := stub.New(t, stub.OK(okBody))
	if _, err := client(t, srv, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: "typesafe"}).AskJSON(request(t)); err != nil {
		t.Fatal(err)
	}
	body := sent(t, srv.Last(t))
	if body["model"] != "jev-latest" || body["state"] != `She wrote "done" \ twice` {
		t.Fatalf("sent %v", body)
	}
}

func TestCallerModelIsKept(t *testing.T) {
	srv := stub.New(t, stub.OK(okBody))
	req := request(t)
	req.Set("model", ojson.NewString("jev-pinned"))
	if _, err := client(t, srv, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: "typesafe"}).AskJSON(req); err != nil {
		t.Fatal(err)
	}
	if m := sent(t, srv.Last(t))["model"]; m != "jev-pinned" {
		t.Fatalf("model = %v", m)
	}
}

func TestANullModelIsFilledInWhereItStands(t *testing.T) {
	srv := stub.New(t, stub.OK(okBody))
	req := parse(t, `{"model":null,"state":"x","questions":{"q":{"type":"noul","instructions":"?"}}}`)
	if _, err := client(t, srv, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: "typesafe"}).AskJSON(req); err != nil {
		t.Fatal(err)
	}
	if got := srv.Last(t).Body; got != `{"model":"jev-latest","state":"x","questions":{"q":{"type":"noul","instructions":"?"}}}` {
		t.Fatalf("sent %s", got)
	}
}

func TestNoKeyFailsNamingTheVariable(t *testing.T) {
	srv := stub.New(t, stub.OK(okBody))
	_, err := client(t, srv, setup{backend: "typesafe"}).AskJSON(request(t))
	wantFailure(t, err, `TYPESAFE_API_KEY`)
	if len(srv.Requests()) != 0 {
		t.Fatal("sent a request without a key")
	}
}

func TestHTTPErrorFailsWithStatusAndRedactedBody(t *testing.T) {
	srv := stub.New(t, stub.Response{Status: 401, Body: `{"detail":"bad key ` + testKey + `"}`})
	_, err := client(t, srv, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: "typesafe"}).AskJSON(request(t))
	wantFailure(t, err, `HTTP 401 from TypeSafe.*bad key`)
	if strings.Contains(err.Error(), testKey) {
		t.Fatal("the key leaked into the error")
	}
}

func TestKeyStraddlingTheExcerptCutLeavesNoPrefix(t *testing.T) {
	for name, c := range map[string]struct {
		want    string
		padding int
		status  int
	}{
		"HTTP error body cut at 500": {"HTTP 401", 495, 401},
		"no-answers body cut at 200": {"no answers", 195, 200},
	} {
		t.Run(name, func(t *testing.T) {
			srv := stub.New(t, stub.Response{Status: c.status, Body: strings.Repeat("x", c.padding) + testKey})
			_, err := client(t, srv, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: "typesafe"}).AskJSON(request(t))
			wantFailure(t, err, c.want)
			if strings.Contains(err.Error(), testKey[:4]) {
				t.Fatalf("a key prefix survived: %s", err)
			}
		})
	}
}

func TestTimeoutFails(t *testing.T) {
	release := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer hang.Close()
	defer close(release)
	settings, err := Configure(envOf(map[string]string{"TYPESAFE_API_KEY": testKey}), "typesafe", "", 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	c, err := settings.WithTypesafeURL(hang.URL).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.AskJSON(request(t))
	wantFailure(t, err, `TypeSafe timed out`)
	if strings.Contains(err.Error(), testKey) {
		t.Fatal("the key leaked into the error")
	}
}

func TestConnectionFailureFails(t *testing.T) {
	_, err := client(t, nil, setup{env: map[string]string{"DECIDE_OLLAMA_URL": stub.ClosedURL(t)}, backend: "ollama"}).AskJSON(request(t))
	wantFailure(t, err, `Ollama request failed`)
}

func TestRedirectIsReportedNotFollowed(t *testing.T) {
	srv := stub.New(t, stub.Response{Status: 302, Body: "moved"})
	_, err := client(t, srv, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: "typesafe"}).AskJSON(request(t))
	wantFailure(t, err, `HTTP 302`)
	if n := len(srv.Requests()); n != 1 {
		t.Fatalf("%d requests, want 1", n)
	}
}

func TestResponseWithoutAnswersFails(t *testing.T) {
	srv := stub.New(t, stub.OK("<html>gateway</html>"))
	_, err := client(t, srv, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: "typesafe"}).AskJSON(request(t))
	wantFailure(t, err, `no answers`)
}

func TestInvalidRequestIsRejectedBeforeAnyCall(t *testing.T) {
	for name, body := range map[string]string{
		"empty questions":   `{"state":"x","questions":{}}`,
		"questions as list": `{"state":"x","questions":[]}`,
		"no questions":      `{"state":"x"}`,
		"no state":          `{"questions":{"q":{"type":"noul","instructions":"?"}}}`,
		"not an object":     `["state"]`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := stub.New(t, stub.OK(okBody))
			_, err := client(t, srv, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: "typesafe"}).AskJSON(parse(t, body))
			var u *UsageError
			if !errors.As(err, &u) {
				t.Fatalf("err = %v, want a UsageError", err)
			}
			if len(srv.Requests()) != 0 {
				t.Fatal("an invalid request was sent")
			}
		})
	}
}

func TestANullStateIsAState(t *testing.T) {
	srv := stub.New(t, stub.OK(okBody))
	if _, err := client(t, srv, setup{backend: "ollama"}).AskJSON(parse(t, `{"state":null,"questions":{"q":{"type":"noul","instructions":"?"}}}`)); err != nil {
		t.Fatal(err)
	}
}

func TestOllamaPostsWithoutAuthHeader(t *testing.T) {
	srv := stub.New(t, stub.OK(okBody))
	if _, err := client(t, srv, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: "ollama"}).AskJSON(request(t)); err != nil {
		t.Fatal(err)
	}
	r := srv.Last(t)
	if r.Path != "/v1/systemone" || r.Header.Get("Authorization") != "" || strings.Contains(r.Body, testKey) {
		t.Fatalf("request = %s %v %s", r.Path, r.Header, r.Body)
	}
	if m := sent(t, r)["model"]; m != "tev1:4b" {
		t.Fatalf("model = %v", m)
	}
}

func TestTimeoutDefaultsPerBackend(t *testing.T) {
	for name, c := range map[string]struct {
		backend string
		timeout time.Duration
		want    time.Duration
	}{
		"typesafe default":        {"typesafe", 0, 20 * time.Second},
		"ollama default":          {"ollama", 0, 120 * time.Second},
		"explicit beats ollama":   {"ollama", 9 * time.Second, 9 * time.Second},
		"explicit beats typesafe": {"typesafe", 9 * time.Second, 9 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			got := client(t, nil, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: c.backend, timeout: c.timeout}).Timeout()
			if got != c.want {
				t.Fatalf("timeout = %s, want %s", got, c.want)
			}
		})
	}
}

func TestEnvSelectsBackendModelAndOllamaURL(t *testing.T) {
	srv := stub.New(t, stub.OK(okBody))
	c := client(t, srv, setup{env: map[string]string{"DECIDE_BACKEND": " OLLAMA ", "DECIDE_MODEL": "tev1:9b", "DECIDE_OLLAMA_URL": srv.URL + "/v1/"}})
	if _, err := c.AskJSON(request(t)); err != nil {
		t.Fatal(err)
	}
	r := srv.Last(t)
	if r.Path != "/v1/systemone" || r.Header.Get("Authorization") != "" {
		t.Fatalf("request = %s %v", r.Path, r.Header)
	}
	if m := sent(t, r)["model"]; m != "tev1:9b" {
		t.Fatalf("model = %v", m)
	}
}

func TestFlagsBeatEnv(t *testing.T) {
	srv := stub.New(t, stub.OK(okBody))
	c := client(t, srv, setup{
		env:     map[string]string{"DECIDE_BACKEND": "ollama", "DECIDE_MODEL": "tev1:4b", "TYPESAFE_API_KEY": testKey},
		backend: "typesafe",
		model:   "jev-pinned",
	})
	if _, err := c.AskJSON(request(t)); err != nil {
		t.Fatal(err)
	}
	r := srv.Last(t)
	if c.Backend() != "typesafe" || r.Header.Get("Authorization") != "Bearer "+testKey {
		t.Fatalf("backend %s, header %v", c.Backend(), r.Header)
	}
	if m := sent(t, r)["model"]; m != "jev-pinned" {
		t.Fatalf("model = %v", m)
	}
}

func TestTypesafeKeepsJevLatestDefault(t *testing.T) {
	if m := client(t, nil, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: "typesafe"}).Model(); m != "jev-latest" {
		t.Fatalf("model = %s", m)
	}
}

func TestRequestModelBeatsConfiguredModel(t *testing.T) {
	srv := stub.New(t, stub.OK(okBody))
	req := request(t)
	req.Set("model", ojson.NewString("other:1b"))
	if _, err := client(t, srv, setup{backend: "ollama", model: "tev1:4b"}).AskJSON(req); err != nil {
		t.Fatal(err)
	}
	if m := sent(t, srv.Last(t))["model"]; m != "other:1b" {
		t.Fatalf("model = %v", m)
	}
}

func TestUnknownBackendIsRejectedNamingTheChoices(t *testing.T) {
	_, err := Configure(envOf(map[string]string{"DECIDE_BACKEND": "nope"}), "", "", 0)
	var u *UsageError
	if !errors.As(err, &u) || !regexp.MustCompile(`DECIDE_BACKEND.*typesafe.*ollama`).MatchString(err.Error()) {
		t.Fatalf("err = %v", err)
	}
}

func TestOllamaHTTPErrorNamesOllama(t *testing.T) {
	srv := stub.New(t, stub.Response{Status: 404, Body: `{"error":"model 'tev1:4b' not found"}`})
	_, err := client(t, srv, setup{backend: "ollama"}).AskJSON(request(t))
	wantFailure(t, err, `HTTP 404 from Ollama.*not found`)
}

const tooLongError = `{"error":"prompt 0 has 8250 tokens; expected 1–8192 (input is never truncated)"}`

func TestContextLengthErrorTruncatesTheLongestStateStringAndRetries(t *testing.T) {
	for name, c := range map[string]struct {
		backend string
		error   string
		status  int
	}{
		"ollama":          {"ollama", tooLongError, 400},
		"ollama size cap": {"ollama", `{"error":"text and schema must not exceed 64 KiB"}`, 413},
		"typesafe":        {"typesafe", `{"detail":"input exceeds the model's context length"}`, 400},
	} {
		t.Run(name, func(t *testing.T) {
			fail := stub.Response{Status: c.status, Body: c.error}
			srv := stub.New(t, fail, fail, stub.OK(`{"model":"m","answers":{"q":{"type":"noul","noul":0.4}}}`))
			req := parse(t, `{"state":{"short":"keep me","body":"`+strings.Repeat("a", 1000)+`"},"questions":{"q":{"type":"noul","instructions":"?"}}}`)

			body, err := client(t, srv, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: c.backend}).AskJSON(req)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(string(body), `{"truncated":true,`) {
				t.Fatalf("body = %s", body)
			}
			reqs := srv.Requests()
			if len(reqs) != 3 {
				t.Fatalf("%d calls, want 3", len(reqs))
			}
			for i, length := range []int{1000, 750, 500} {
				if !strings.Contains(reqs[i].Body, "keep me") {
					t.Errorf("call %d dropped the shorter string", i+1)
				}
				if !regexp.MustCompile(`"body":"a{` + itoa(length) + `}"`).MatchString(reqs[i].Body) {
					t.Errorf("call %d did not send %d chars: %s", i+1, length, reqs[i].Body)
				}
			}
			if got := req.Get("state").Get("body").Str; len(got) != 1000 {
				t.Fatal("the caller's request was modified")
			}
		})
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestTruncationCountsCharactersNotBytes(t *testing.T) {
	fail := stub.Response{Status: 400, Body: tooLongError}
	srv := stub.New(t, fail, stub.OK(`{"answers":{}}`))
	if _, err := client(t, srv, setup{backend: "ollama"}).AskJSON(parse(t, `{"state":"ééééàààà","questions":{"q":{"type":"noul","instructions":"?"}}}`)); err != nil {
		t.Fatal(err)
	}
	if got := sent(t, srv.Requests()[1])["state"]; got != "ééééàà" {
		t.Fatalf("state = %v", got)
	}
}

func TestTruncationGivesUpAfterAQuarterAndFails(t *testing.T) {
	srv := stub.New(t, stub.Response{Status: 400, Body: tooLongError})
	_, err := client(t, srv, setup{backend: "ollama"}).AskJSON(parse(t, `{"state":"`+strings.Repeat("b", 400)+`","questions":{"q":{"type":"noul","instructions":"?"}}}`))
	wantFailure(t, err, `HTTP 400`)
	reqs := srv.Requests()
	if len(reqs) != 4 {
		t.Fatalf("%d calls, want 4: full, 75%%, 50%%, 25%%", len(reqs))
	}
	if !regexp.MustCompile(`"state":"b{100}"`).MatchString(reqs[3].Body) {
		t.Fatalf("last call = %s", reqs[3].Body)
	}
}

func TestNoStringInTheStateMeansNoRetry(t *testing.T) {
	srv := stub.New(t, stub.Response{Status: 400, Body: tooLongError})
	_, err := client(t, srv, setup{backend: "ollama"}).AskJSON(parse(t, `{"state":[1,2,3],"questions":{"q":{"type":"noul","instructions":"?"}}}`))
	wantFailure(t, err, `HTTP 400`)
	if n := len(srv.Requests()); n != 1 {
		t.Fatalf("%d calls, want 1", n)
	}
}

func TestOtherHTTP400IsNotRetried(t *testing.T) {
	srv := stub.New(t, stub.Response{Status: 400, Body: `{"error":"invalid question type"}`}, stub.OK(okBody))
	_, err := client(t, srv, setup{backend: "ollama"}).AskJSON(request(t))
	wantFailure(t, err, `HTTP 400`)
	if n := len(srv.Requests()); n != 1 {
		t.Fatalf("%d calls, want 1", n)
	}
}

func TestTruncatedFlagIsAddedWithoutReencodingAPassthroughBody(t *testing.T) {
	ok := `{"model":"tev1","answers":{"q":{"type":"noul","noul":0.40}},"usage":{"x":{}}}`
	srv := stub.New(t, stub.Response{Status: 400, Body: tooLongError}, stub.OK(ok))
	body, err := client(t, srv, setup{backend: "ollama"}).AskJSON(parse(t, `{"state":"`+strings.Repeat("c", 100)+`","questions":{"q":{"type":"noul","instructions":"?"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"truncated":true,"model":"tev1","answers":{"q":{"type":"noul","noul":0.40}},"usage":{"x":{}}}`; string(body) != want {
		t.Fatalf("body = %s", body)
	}
}

func TestAutoWithATypesafeKeyUsesTypesafe(t *testing.T) {
	c := client(t, nil, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey, "DECIDE_OLLAMA_URL": stub.ClosedURL(t)}})
	if c.Backend() != "typesafe" || c.Model() != "jev-latest" {
		t.Fatalf("resolved %s (%s)", c.Backend(), c.Model())
	}
	if !strings.Contains(c.SelectionNote(), "auto → typesafe") || strings.Contains(c.SelectionNote(), testKey) {
		t.Fatalf("note = %q", c.SelectionNote())
	}
}

func TestAutoWithoutAKeyUsesAReachableOllama(t *testing.T) {
	srv := stub.New(t, stub.Response{Status: 404, Body: "not here"})
	c := client(t, srv, setup{})
	if c.Backend() != "ollama" || c.Model() != "tev1:4b" {
		t.Fatalf("resolved %s (%s)", c.Backend(), c.Model())
	}
	if !strings.Contains(c.SelectionNote(), "auto → ollama") {
		t.Fatalf("note = %q", c.SelectionNote())
	}
}

func TestAutoWithoutAKeyOrOllamaFails(t *testing.T) {
	settings, err := Configure(envOf(map[string]string{"DECIDE_OLLAMA_URL": stub.ClosedURL(t)}), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = settings.Resolve()
	wantFailure(t, err, `TYPESAFE_API_KEY.*Ollama`)
}

func TestNamedBackendsLogNoSelectionNote(t *testing.T) {
	for _, backend := range []string{"typesafe", "ollama"} {
		if note := client(t, nil, setup{env: map[string]string{"TYPESAFE_API_KEY": testKey}, backend: backend}).SelectionNote(); note != "" {
			t.Errorf("%s note = %q", backend, note)
		}
	}
}

// claude stays a way to opt out of TypeSafe: it never resolves to typesafe, whatever keys exist.
func TestClaudeBackendsAreNotBuiltYet(t *testing.T) {
	for _, backend := range []string{"claude", "claude-api", "claude-cli"} {
		settings, err := Configure(envOf(map[string]string{"TYPESAFE_API_KEY": testKey}), backend, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = settings.Resolve()
		wantFailure(t, err, backend+` backend is not built yet`)
	}
}

func TestAResponseOverTheCapFails(t *testing.T) {
	srv := stub.New(t, stub.OK(`{"answers":{},"pad":"`+strings.Repeat("p", maxResponseBytes)+`"}`))
	_, err := client(t, srv, setup{backend: "ollama"}).AskJSON(request(t))
	wantFailure(t, err, `Ollama response too large: over 8 MiB`)
}

func TestAResponseAtTheCapIsRead(t *testing.T) {
	head := `{"answers":{},"pad":"`
	srv := stub.New(t, stub.OK(head+strings.Repeat("p", maxResponseBytes-len(head)-2)+`"}`))
	body, err := client(t, srv, setup{backend: "ollama"}).AskJSON(request(t))
	if err != nil || len(body) != maxResponseBytes {
		t.Fatalf("len %d, err %v", len(body), err)
	}
}
