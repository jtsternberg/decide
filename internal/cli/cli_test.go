package cli

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/jtsternberg/decide/internal/decision"
	"github.com/jtsternberg/decide/internal/stub"
)

// decide's exit code is its published contract (0 answers, 1 bad input, 2 fall back), so it is pinned.

const testKey = "test-key-not-real-a19f04"

const request = `{"state":"x","questions":{"q":{"type":"noul","instructions":"?"}}}`

type result struct {
	stdout, stderr string
	exit           int
}

type run struct {
	stdin     string
	args      []string
	env       map[string]string // merged over a typesafe backend with a key
	stdinTTY  bool
	stderrTTY bool
}

func (r run) in(t *testing.T, srv *stub.Server) result {
	t.Helper()
	env := map[string]string{"TYPESAFE_API_KEY": testKey, "DECIDE_BACKEND": "typesafe", "DECIDE_OLLAMA_URL": srv.URL + "/v1"}
	for k, v := range r.env {
		env[k] = v
	}
	var stdout, stderr bytes.Buffer
	exit := Run(Env{
		Args:        r.args,
		Stdin:       strings.NewReader(r.stdin),
		Stdout:      &stdout,
		Stderr:      &stderr,
		StdinTTY:    r.stdinTTY,
		StderrTTY:   r.stderrTTY,
		Getenv:      func(name string) string { return env[name] },
		Version:     "v9.9.9-test",
		TypesafeURL: srv.URL + "/typesafe/v1/systemone",
	})
	return result{stdout.String(), stderr.String(), exit}
}

// Exit 1 promises nothing was sent, not even a probe.
func assertUsageExit(t *testing.T, res result, srv *stub.Server) {
	t.Helper()
	if res.exit != 1 {
		t.Fatalf("exit = %d, want 1; stderr: %s", res.exit, res.stderr)
	}
	if res.stdout != "" {
		t.Fatalf("stdout = %q, want empty", res.stdout)
	}
	if n := len(srv.Requests()); n != 0 {
		t.Fatalf("an exit-1 path sent %d requests", n)
	}
}

func assertOK(t *testing.T, res result) {
	t.Helper()
	if res.exit != 0 {
		t.Fatalf("exit = %d; stderr: %s", res.exit, res.stderr)
	}
}

const (
	yesBody = `{"model":"jev-test","answers":{"ask":{"type":"noul","noul":0.9}}}`
	noBody  = `{"model":"jev-test","answers":{"ask":{"type":"noul","noul":0.1}}}`
)

func TestAnswersArePrintedAsJSONWithExitZero(t *testing.T) {
	srv := stub.New(t, stub.OK(`{"model":"jev-test","answers":{"q":{"type":"noul","noul":0.2}},"usage":{"input_tokens":5}}`))
	res := run{stdin: request, args: []string{"--input=json"}}.in(t, srv)
	assertOK(t, res)
	var out struct {
		Answers map[string]struct{ Noul float64 }
	}
	if err := json.Unmarshal([]byte(res.stdout), &out); err != nil || out.Answers["q"].Noul != 0.2 {
		t.Fatalf("stdout = %q (%v)", res.stdout, err)
	}
}

// The contract is the API's body byte-for-byte; a re-encode that turns {} into [] or 0.20 into 0.2 breaks it.
func TestRequestAndResponseBodiesPassThroughUnchanged(t *testing.T) {
	body := `{"model":"jev-test","answers":{"q":{"type":"noul","noul":0.20}},"usage":{"x":{}},"extra":[]}`
	srv := stub.New(t, stub.OK(body))
	res := run{stdin: `{"state":{},"questions":{"q":{"type":"noul","instructions":"?","criteria":{}}}}`, args: []string{"--input=json"}}.in(t, srv)
	assertOK(t, res)
	if res.stdout != body+"\n" {
		t.Fatalf("stdout = %q", res.stdout)
	}
	if got := srv.Last(t).Body; got != `{"state":{},"questions":{"q":{"type":"noul","instructions":"?","criteria":{}}},"model":"jev-latest"}` {
		t.Fatalf("sent %s", got)
	}
}

func TestBackendFailureExitsTwoWithMessageAndNoKey(t *testing.T) {
	srv := stub.New(t, stub.Response{Status: 401, Body: `{"detail":"Invalid API key ` + testKey + `"}`})
	res := run{stdin: request, args: []string{"--input=json"}}.in(t, srv)
	if res.exit != 2 || res.stdout != "" {
		t.Fatalf("exit %d, stdout %q", res.exit, res.stdout)
	}
	if !strings.Contains(res.stderr, "HTTP 401") || strings.Contains(res.stderr, testKey) {
		t.Fatalf("stderr = %q", res.stderr)
	}
}

func TestInvalidJSONExitsOne(t *testing.T) {
	srv := stub.New(t, stub.OK("{}"))
	res := run{stdin: "not json", args: []string{"--input=json"}}.in(t, srv)
	assertUsageExit(t, res, srv)
	if !strings.Contains(res.stderr, "JSON") {
		t.Fatalf("stderr = %q", res.stderr)
	}
}

func TestMissingQuestionsExitsOne(t *testing.T) {
	srv := stub.New(t, stub.OK("{}"))
	assertUsageExit(t, run{stdin: `{"state":"x"}`, args: []string{"--input=json"}}.in(t, srv), srv)
}

func TestBadTimeoutExitsOne(t *testing.T) {
	srv := stub.New(t, stub.OK("{}"))
	assertUsageExit(t, run{stdin: request, args: []string{"--input=json", "--timeout=abc"}}.in(t, srv), srv)
}

func TestOllamaBackendFlagSendsNoKey(t *testing.T) {
	srv := stub.New(t, stub.OK(`{"model":"tev1:4b","answers":{"q":{"type":"noul","noul":0.2}}}`))
	res := run{stdin: request, args: []string{"--input=json", "--backend=ollama", "--model=tev1:9b"}}.in(t, srv)
	assertOK(t, res)
	r := srv.Last(t)
	if r.Path != "/v1/systemone" || !strings.Contains(r.Body, `"model":"tev1:9b"`) {
		t.Fatalf("sent %s %s", r.Path, r.Body)
	}
	if r.Header.Get("Authorization") != "" || strings.Contains(r.Body, testKey) {
		t.Fatal("ollama was sent the key")
	}
}

func TestBackendFlagBeatsEnv(t *testing.T) {
	srv := stub.New(t, stub.OK(`{"model":"jev-test","answers":{"q":{"type":"noul","noul":0.2}}}`))
	assertOK(t, run{stdin: request, args: []string{"--input=json", "--backend=typesafe"}, env: map[string]string{"DECIDE_BACKEND": "ollama"}}.in(t, srv))
	if p := srv.Last(t).Path; p != "/typesafe/v1/systemone" {
		t.Fatalf("posted to %s, want the typesafe endpoint", p)
	}
}

func TestUnknownBackendExitsOne(t *testing.T) {
	srv := stub.New(t, stub.OK("{}"))
	res := run{stdin: request, args: []string{"--input=json", "--backend=nope"}}.in(t, srv)
	assertUsageExit(t, res, srv)
	if !strings.Contains(res.stderr, "ollama") {
		t.Fatalf("stderr = %q", res.stderr)
	}
}

func TestUnknownEnvBackendExitsOne(t *testing.T) {
	srv := stub.New(t, stub.OK("{}"))
	assertUsageExit(t, run{stdin: request, args: []string{"--input=json"}, env: map[string]string{"DECIDE_BACKEND": "nope"}}.in(t, srv), srv)
}

func TestTypesafeIsTheDefaultWhenItsKeyIsSet(t *testing.T) {
	srv := stub.New(t, stub.OK(`{"model":"jev-test","answers":{"q":{"type":"noul","noul":0.2}}}`))
	res := run{stdin: request, args: []string{"--input=json", "--verbose"}, env: map[string]string{"DECIDE_BACKEND": ""}}.in(t, srv)
	assertOK(t, res)
	if p := srv.Last(t).Path; p != "/typesafe/v1/systemone" {
		t.Fatalf("posted to %s", p)
	}
	if !strings.Contains(res.stderr, "auto → typesafe") || strings.Contains(res.stdout+res.stderr, testKey) {
		t.Fatalf("stderr = %q", res.stderr)
	}
}

func TestAutoFallsBackToAReachableOllama(t *testing.T) {
	srv := stub.New(t, stub.OK(`{"model":"tev1:4b","answers":{"ask":{"type":"noul","noul":0.7}}}`))
	res := run{args: []string{"--verbose", "Is it?"}, env: map[string]string{"DECIDE_BACKEND": "", "TYPESAFE_API_KEY": ""}}.in(t, srv)
	assertOK(t, res)
	if res.stdout != "true\n" || !strings.Contains(res.stderr, "auto → ollama") {
		t.Fatalf("stdout %q, stderr %q", res.stdout, res.stderr)
	}
	if strings.Count(res.stderr, "\n") != 1 {
		t.Fatalf("--verbose prints one line: %q", res.stderr)
	}
	if p := srv.Last(t).Path; p != "/v1/systemone" {
		t.Fatalf("posted to %s", p)
	}
}

func TestAutoWithNoBackendExitsTwo(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	res := run{args: []string{"Is it?"}, env: map[string]string{"DECIDE_BACKEND": "", "TYPESAFE_API_KEY": "", "DECIDE_OLLAMA_URL": stub.ClosedURL(t)}}.in(t, srv)
	if res.exit != 2 || res.stdout != "" || !strings.Contains(res.stderr, "TYPESAFE_API_KEY") {
		t.Fatalf("exit %d, stdout %q, stderr %q", res.exit, res.stdout, res.stderr)
	}
}

func TestClaudeBackendsExitTwoNotBuiltYet(t *testing.T) {
	for _, backend := range []string{"claude", "claude-api", "claude-cli"} {
		srv := stub.New(t, stub.OK(yesBody))
		res := run{stdin: request, args: []string{"--input=json", "--backend=" + backend}}.in(t, srv)
		if res.exit != 2 || res.stdout != "" || !strings.Contains(res.stderr, "not built yet") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", backend, res.exit, res.stdout, res.stderr)
		}
		if len(srv.Requests()) != 0 {
			t.Errorf("%s sent a request", backend)
		}
	}
}

// A bad request is still exit 1 on a backend that would fail: input is checked first.
func TestInvalidRequestBeatsAnUnbuiltBackend(t *testing.T) {
	srv := stub.New(t, stub.OK("{}"))
	assertUsageExit(t, run{stdin: `{"state":"x"}`, args: []string{"--input=json", "--backend=claude"}}.in(t, srv), srv)
}

func TestHelpNamesEveryBackendAndBothModes(t *testing.T) {
	srv := stub.New(t)
	res := run{args: []string{"--help"}}.in(t, srv)
	assertOK(t, res)
	if !strings.Contains(res.stdout, "auto (default)") || !strings.Contains(res.stdout, "--input=json") {
		t.Fatalf("help = %s", res.stdout)
	}
	for _, backend := range decision.Backends {
		if !regexp.MustCompile(`\b` + regexp.QuoteMeta(backend) + `[,| ]`).MatchString(res.stdout) {
			t.Errorf("help does not name %s", backend)
		}
	}
}

func TestVersion(t *testing.T) {
	res := run{args: []string{"--version"}}.in(t, stub.New(t))
	if res.exit != 0 || res.stdout != "decide v9.9.9-test\n" {
		t.Fatalf("exit %d, stdout %q", res.exit, res.stdout)
	}
}

func TestAQuestionIsTheDefaultModeAndPipedStdinIsItsState(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	res := run{stdin: "the shopping list\n", args: []string{"Does this mention fruit?"}, env: map[string]string{"DECIDE_BACKEND": ""}}.in(t, srv)
	assertOK(t, res)
	if res.stdout != "true\n" {
		t.Fatalf("stdout = %q", res.stdout)
	}
	if res.stderr != "" {
		t.Fatalf("the backend line is --verbose only: %q", res.stderr)
	}
	if got := srv.Last(t).Body; got != `{"state":"the shopping list","questions":{"ask":{"type":"noul","instructions":"Does this mention fruit?"}},"model":"jev-latest"}` {
		t.Fatalf("sent %s", got)
	}
}

// Unquoted words still make one question, the way echo joins them.
func TestQuestionWordsAreJoinedIntoOneQuestion(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	assertOK(t, run{args: []string{"--backend=typesafe", "Is", "water", "wet?"}}.in(t, srv))
	if got := srv.Last(t).Body; got != `{"state":"","questions":{"ask":{"type":"noul","instructions":"Is water wet?"}},"model":"jev-latest"}` {
		t.Fatalf("sent %s", got)
	}
}

func TestBlankQuestionExitsOne(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	assertUsageExit(t, run{args: []string{"  "}}.in(t, srv), srv)
}

// Without a terminal there is nowhere to prompt, so no question must fail rather than read stdin as the question.
func TestNoQuestionWithoutATerminalExitsOnePointingAtJSONInput(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	res := run{stdin: request}.in(t, srv)
	assertUsageExit(t, res, srv)
	if !strings.Contains(res.stderr, "--input=json") {
		t.Fatalf("stderr = %q", res.stderr)
	}
}

func TestATerminalPromptsForTheQuestionAndReadsNoState(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	res := run{stdin: "Is it raining?\nleftover", stdinTTY: true}.in(t, srv)
	assertOK(t, res)
	if !strings.HasPrefix(res.stderr, "question: ") {
		t.Fatalf("stderr = %q", res.stderr)
	}
	if got := srv.Last(t).Body; got != `{"state":"","questions":{"ask":{"type":"noul","instructions":"Is it raining?"}},"model":"jev-latest"}` {
		t.Fatalf("sent %s", got)
	}
}

func TestJSONInputTakesNoQuestion(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	assertUsageExit(t, run{stdin: request, args: []string{"--input=json", "Is it?"}}.in(t, srv), srv)
}

func TestQuestionAnsweredNoPrintsFalse(t *testing.T) {
	srv := stub.New(t, stub.OK(noBody))
	if res := (run{args: []string{"Is the sea dry?"}}.in(t, srv)); res.stdout != "false\n" {
		t.Fatalf("stdout = %q", res.stdout)
	}
}

func TestAResponseWithoutAYesNoExitsTwo(t *testing.T) {
	srv := stub.New(t, stub.OK(`{"model":"jev-test","answers":{}}`))
	res := run{args: []string{"Is it?"}}.in(t, srv)
	if res.exit != 2 || res.stdout != "" || !strings.Contains(res.stderr, "no yes/no answer") {
		t.Fatalf("exit %d, stdout %q, stderr %q", res.exit, res.stdout, res.stderr)
	}
}

func TestOutputJSONPrintsTheFullResponse(t *testing.T) {
	body := `{"model":"jev-test","answers":{"ask":{"type":"noul","noul":0.6}}}`
	srv := stub.New(t, stub.OK(body))
	if res := (run{args: []string{"--output=json", "Is it?"}}.in(t, srv)); res.stdout != body+"\n" {
		t.Fatalf("stdout = %q", res.stdout)
	}
}

func TestVerbosePrintsTheBackendLine(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	res := run{args: []string{"--verbose", "Is it?"}, env: map[string]string{"DECIDE_BACKEND": ""}}.in(t, srv)
	if res.stdout != "true\n" || !strings.Contains(res.stderr, "auto → typesafe") {
		t.Fatalf("stdout %q, stderr %q", res.stdout, res.stderr)
	}
}

// Several questions have no single true/false, so JSON input answers in JSON only.
func TestJSONInputRejectsBoolOutput(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	assertUsageExit(t, run{stdin: request, args: []string{"--input=json", "--output=bool"}}.in(t, srv), srv)
}

func TestUnknownOutputExitsOne(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	assertUsageExit(t, run{args: []string{"--output=xml", "Is it?"}}.in(t, srv), srv)
}

func TestUnknownFlagExitsOne(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	res := run{args: []string{"--colour", "Is it?"}}.in(t, srv)
	assertUsageExit(t, res, srv)
	if !strings.Contains(res.stderr, "unknown argument '--colour'") {
		t.Fatalf("stderr = %q", res.stderr)
	}
}

func TestDoubleDashEndsTheFlagsSoAQuestionCanStartWithADash(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	res := run{stdin: "state", args: []string{"--", "-x means exclude?", "--verbose"}}.in(t, srv)
	assertOK(t, res)
	if res.stdout != "true\n" || !strings.Contains(srv.Last(t).Body, `"instructions":"-x means exclude? --verbose"`) {
		t.Fatalf("stdout %q, sent %s", res.stdout, srv.Last(t).Body)
	}
}

// The backend line is for a person at a terminal; a script reading stderr gets nothing on success.
func TestNoBackendLineWhenStderrIsNotATerminal(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	res := run{stdin: "state", args: []string{"Is it?"}}.in(t, srv)
	assertOK(t, res)
	if res.stderr != "" {
		t.Fatalf("stderr = %q", res.stderr)
	}
}

func TestBackendLineWhenStderrIsATerminal(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	res := run{stdin: "state", args: []string{"Is it?"}, stderrTTY: true}.in(t, srv)
	assertOK(t, res)
	if res.stderr != "decide: → typesafe (jev-latest)\n" {
		t.Fatalf("stderr = %q", res.stderr)
	}
}

func TestPipedStateThatIsNotUTF8ExitsOne(t *testing.T) {
	srv := stub.New(t, stub.OK(yesBody))
	assertUsageExit(t, run{stdin: "caf\xe9", args: []string{"Is it?"}}.in(t, srv), srv)
}
