// Package ojson is a JSON value that keeps object key order, the difference between {} and [],
// and every number exactly as written, so a request can be edited and re-sent without the
// re-encoding drift encoding/json's maps and float64s would add.
package ojson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

type Kind int

const (
	Null Kind = iota
	Bool
	Number
	String
	Array
	Object
)

type Member struct {
	Key string
	Val *Value
}

type Value struct {
	Kind    Kind
	Bool    bool
	Num     string // the number's literal text
	Str     string
	Arr     []*Value
	Members []Member
}

func NewString(s string) *Value { return &Value{Kind: String, Str: s} }

func NewObject(members ...Member) *Value { return &Value{Kind: Object, Members: members} }

// Parse reads exactly one JSON value. Input that is not valid UTF-8 is rejected rather than
// silently repaired. A repeated object key keeps its first position and its last value.
func Parse(data []byte) (*Value, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("invalid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after the JSON value")
	}
	return v, nil
}

func parseValue(dec *json.Decoder) (*Value, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case nil:
		return &Value{Kind: Null}, nil
	case bool:
		return &Value{Kind: Bool, Bool: t}, nil
	case json.Number:
		return &Value{Kind: Number, Num: t.String()}, nil
	case string:
		return NewString(t), nil
	case json.Delim:
		switch t {
		case '[':
			v := &Value{Kind: Array, Arr: []*Value{}}
			for dec.More() {
				item, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				v.Arr = append(v.Arr, item)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return v, nil
		case '{':
			v := NewObject()
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := keyTok.(string)
				if !ok {
					return nil, fmt.Errorf("object key is not a string: %v", keyTok)
				}
				item, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				v.Set(key, item)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return v, nil
		}
	}
	return nil, fmt.Errorf("unexpected token %v", tok)
}

// last is the index of key's last member, or -1. A key that appears more than once means its
// last value; Get, Set, WithString and Encode all agree on that.
func (v *Value) last(key string) int {
	for i := len(v.Members) - 1; i >= 0; i-- {
		if v.Members[i].Key == key {
			return i
		}
	}
	return -1
}

// Get returns the member's value, or nil when v is not an object or has no such key.
func (v *Value) Get(key string) *Value {
	if v == nil || v.Kind != Object {
		return nil
	}
	if i := v.last(key); i >= 0 {
		return v.Members[i].Val
	}
	return nil
}

// Has reports whether the key is present, even with a null value.
func (v *Value) Has(key string) bool {
	return v.Get(key) != nil
}

// Set replaces the key's value where it stands, or appends the key when it is new.
func (v *Value) Set(key string, val *Value) {
	if i := v.last(key); i >= 0 {
		v.Members[i].Val = val
		return
	}
	v.Members = append(v.Members, Member{Key: key, Val: val})
}

// Encode writes compact JSON, each object key once, at its first position with its last value: no escaped slashes, unicode as UTF-8 (U+2028 and U+2029 escaped).
func (v *Value) Encode() []byte {
	var b bytes.Buffer
	v.encode(&b)
	return b.Bytes()
}

func (v *Value) encode(b *bytes.Buffer) {
	switch v.Kind {
	case Null:
		b.WriteString("null")
	case Bool:
		if v.Bool {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case Number:
		b.WriteString(v.Num)
	case String:
		encodeString(b, v.Str)
	case Array:
		b.WriteByte('[')
		for i, item := range v.Arr {
			if i > 0 {
				b.WriteByte(',')
			}
			item.encode(b)
		}
		b.WriteByte(']')
	case Object:
		b.WriteByte('{')
		seen := make(map[string]bool, len(v.Members))
		for _, m := range v.Members {
			if seen[m.Key] {
				continue
			}
			if len(seen) > 0 {
				b.WriteByte(',')
			}
			seen[m.Key] = true
			encodeString(b, m.Key)
			b.WriteByte(':')
			v.Get(m.Key).encode(b)
		}
		b.WriteByte('}')
	}
}

func encodeString(b *bytes.Buffer, s string) {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	b.Write(bytes.TrimSuffix(tmp.Bytes(), []byte("\n")))
}

// Path addresses a value inside another: object keys and array indexes, outermost first.
type Path []any

// LongestString finds the longest string in v, counted in characters; the first one wins a tie.
// ok is false when v holds no string at all.
func (v *Value) LongestString() (path Path, s string, ok bool) {
	return v.longest(Path{})
}

func (v *Value) longest(at Path) (Path, string, bool) {
	switch v.Kind {
	case String:
		return at, v.Str, true
	case Array:
		var best Path
		var bestS string
		found := false
		for i, item := range v.Arr {
			p, s, ok := item.longest(append(append(Path{}, at...), i))
			if ok && (!found || utf8.RuneCountInString(s) > utf8.RuneCountInString(bestS)) {
				best, bestS, found = p, s, true
			}
		}
		return best, bestS, found
	case Object:
		var best Path
		var bestS string
		found := false
		for i, m := range v.Members {
			if v.last(m.Key) != i {
				continue // shadowed by a later duplicate: never sent
			}
			p, s, ok := m.Val.longest(append(append(Path{}, at...), m.Key))
			if ok && (!found || utf8.RuneCountInString(s) > utf8.RuneCountInString(bestS)) {
				best, bestS, found = p, s, true
			}
		}
		return best, bestS, found
	}
	return nil, "", false
}

// WithString returns a copy of v with the string at path replaced; v itself is left unchanged.
func (v *Value) WithString(path Path, replacement string) *Value {
	if len(path) == 0 {
		return NewString(replacement)
	}
	cp := *v
	switch k := path[0].(type) {
	case int:
		cp.Arr = append([]*Value{}, v.Arr...)
		cp.Arr[k] = v.Arr[k].WithString(path[1:], replacement)
	case string:
		cp.Members = append([]Member{}, v.Members...)
		if i := v.last(k); i >= 0 {
			cp.Members[i].Val = v.Members[i].Val.WithString(path[1:], replacement)
		}
	}
	return &cp
}

// CutRunes returns the first n characters of s.
func CutRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}
