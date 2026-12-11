package decision

import (
	"errors"
	"strings"
	"testing"
)

func TestBuildsOneNoulQuestionOverTheStateText(t *testing.T) {
	req, err := BuildAsk("  Is this note about the garden?  ", "Water the tomatoes on Tuesday\n")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"state":"Water the tomatoes on Tuesday","questions":{"ask":{"type":"noul","instructions":"Is this note about the garden?"}}}`
	if got := string(req.Encode()); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// A bare question is judged from general knowledge; the backends accept an empty state.
func TestNoStateSendsAnEmptyString(t *testing.T) {
	req, err := BuildAsk("Is water wet?", "")
	if err != nil {
		t.Fatal(err)
	}
	if s := req.Get("state"); s.Str != "" {
		t.Fatalf("state = %q, want empty", s.Str)
	}
}

func TestBlankQuestionIsRejected(t *testing.T) {
	_, err := BuildAsk("  \n", "x")
	var u *UsageError
	if !errors.As(err, &u) {
		t.Fatalf("err = %v, want a UsageError", err)
	}
}

var verdictClient = &Client{backend: BackendTypesafe, key: testKey}

// A noul at exactly 0.5 is a coin flip; it reads as yes so a "no" always means the model leaned no.
func TestVerdictIsYesFromHalfUp(t *testing.T) {
	for body, want := range map[string]bool{
		`{"answers":{"ask":{"type":"noul","noul":0.5}}}`:  true,
		`{"answers":{"ask":{"type":"noul","noul":1.0}}}`:  true,
		`{"answers":{"ask":{"type":"noul","noul":1}}}`:    true,
		`{"answers":{"ask":{"type":"noul","noul":0.49}}}`: false,
	} {
		got, err := verdictClient.Verdict([]byte(body))
		if err != nil || got != want {
			t.Errorf("Verdict(%s) = %v, %v; want %v", body, got, err, want)
		}
	}
}

func TestVerdictWithoutANoulFails(t *testing.T) {
	for _, body := range []string{
		`{"answers":{}}`,
		`{"answers":{"ask":{"noul":null}}}`,
		`{"answers":{"ask":{"noul":"0.9"}}}`,
		`{"answers":[]}`,
		`not json`,
	} {
		_, err := verdictClient.Verdict([]byte(body))
		var f *Failure
		if !errors.As(err, &f) {
			t.Errorf("Verdict(%s) err = %v, want a Failure", body, err)
		}
	}
}

// The failure quotes the body like the HTTP paths do: redacted first, then cut to 200 characters.
func TestVerdictFailureQuotesABoundedRedactedExcerpt(t *testing.T) {
	body := `{"answers":{},"echo":"` + strings.Repeat("y", 150) + testKey + strings.Repeat("z", 300) + `"}`
	_, err := verdictClient.Verdict([]byte(body))
	wantFailure(t, err, `TypeSafe response has no yes/no answer: \{"answers"`)
	if strings.Contains(err.Error(), testKey[:4]) {
		t.Fatalf("the key leaked: %s", err)
	}
	if !strings.Contains(err.Error(), "[redacted]") || strings.Contains(err.Error(), strings.Repeat("z", 100)) {
		t.Fatalf("not a bounded, redacted excerpt: %s", err)
	}
}
