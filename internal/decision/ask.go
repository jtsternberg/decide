package decision

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jtsternberg/decide/internal/ojson"
)

// QuestionID is the id of the one question the default (yes/no) mode asks.
const QuestionID = "ask"

// YesAt is the noul at or above which an answer reads as yes. Exactly 0.5 is a coin flip; it
// reads as yes so that a "no" always means the model leaned no.
const YesAt = 0.5

// BuildAsk turns one plain-text yes/no question and the piped state into a request.
func BuildAsk(question, state string) (*ojson.Value, error) {
	question = strings.Trim(question, " \t\n\r\x00\x0B")
	if question == "" {
		return nil, usage("the question is blank")
	}
	return ojson.NewObject(
		ojson.Member{Key: "state", Val: ojson.NewString(strings.TrimRight(state, "\r\n"))},
		ojson.Member{Key: "questions", Val: ojson.NewObject(
			ojson.Member{Key: QuestionID, Val: ojson.NewObject(
				ojson.Member{Key: "type", Val: ojson.NewString("noul")},
				ojson.Member{Key: "instructions", Val: ojson.NewString(question)},
			)},
		)},
	), nil
}

// Verdict is the model's yes or no on the question BuildAsk asked, read from the response body.
func (c *Client) Verdict(response []byte) (bool, error) {
	v, err := ojson.Parse(response)
	if err == nil {
		if noul := v.Get("answers").Get(QuestionID).Get("noul"); noul != nil && noul.Kind == ojson.Number {
			var n float64
			if json.Unmarshal([]byte(noul.Num), &n) == nil {
				return n >= YesAt, nil
			}
		}
	}
	return false, failure(fmt.Sprintf("%s response has no yes/no answer: %s", c.service(), c.excerpt(response, 200)))
}

// Validate rejects a request no backend can answer, before anything is sent.
func Validate(request *ojson.Value) error {
	if request == nil || request.Kind != ojson.Object {
		return usage(`stdin must be a JSON object: {"state": ..., "questions": {...}}`)
	}
	if !request.Has("state") {
		return usage(`request needs a "state"`)
	}
	q := request.Get("questions")
	if q == nil || q.Kind != ojson.Object || len(q.Members) == 0 {
		return usage(`request needs a non-empty "questions" object`)
	}
	return nil
}
