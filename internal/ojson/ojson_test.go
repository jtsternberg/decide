package ojson

import "testing"

func TestRoundTripKeepsOrderEmptiesAndNumberLiterals(t *testing.T) {
	for _, in := range []string{
		`{"b":1,"a":{},"c":[],"d":0.20,"e":1.0,"f":12345678901234567890,"g":null,"h":true}`,
		`{"s":"a/b \"q\" \\ é \u2028 <tag> &amp;","t":"\u0001\b\f\n\r\t"}`,
		`[]`,
		`"x"`,
	} {
		v, err := Parse([]byte(in))
		if err != nil {
			t.Fatalf("Parse(%s): %v", in, err)
		}
		if got := string(v.Encode()); got != in {
			t.Errorf("round trip\n got  %s\n want %s", got, in)
		}
	}
}

func TestEscapedUnicodeIsWrittenAsUTF8(t *testing.T) {
	v, err := Parse([]byte(`{"s":"café"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(v.Encode()); got != `{"s":"café"}` {
		t.Fatalf("got %s", got)
	}
}

func TestARepeatedKeyKeepsItsPlaceAndTheLastValue(t *testing.T) {
	v, err := Parse([]byte(`{"a":1,"b":2,"a":3}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(v.Encode()); got != `{"a":3,"b":2}` {
		t.Fatalf("got %s", got)
	}
}

func TestInvalidInputIsRejected(t *testing.T) {
	for _, in := range []string{``, `{`, `{"a" 1}`, `{"a":1} x`, `[1,]`, "\"\xff\""} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("Parse(%q) accepted", in)
		}
	}
}

func TestLongestStringAndWithString(t *testing.T) {
	v, err := Parse([]byte(`{"short":"ab","list":["xyz",{"deep":"wxyz"}],"tie":"vxyz"}`))
	if err != nil {
		t.Fatal(err)
	}
	path, s, ok := v.LongestString()
	if !ok || s != "wxyz" {
		t.Fatalf("longest = %v %q %v; the first of a tie wins", path, s, ok)
	}
	cut := v.WithString(path, "w")
	if got := string(cut.Encode()); got != `{"short":"ab","list":["xyz",{"deep":"w"}],"tie":"vxyz"}` {
		t.Fatalf("cut = %s", got)
	}
	if got := string(v.Encode()); got != `{"short":"ab","list":["xyz",{"deep":"wxyz"}],"tie":"vxyz"}` {
		t.Fatalf("the original changed: %s", got)
	}
	if _, _, ok := (&Value{Kind: Number, Num: "1"}).LongestString(); ok {
		t.Fatal("a number holds no string")
	}
}

func TestCutRunes(t *testing.T) {
	if got := CutRunes("ééé", 2); got != "éé" {
		t.Fatalf("got %q", got)
	}
	if got := CutRunes("ab", 5); got != "ab" {
		t.Fatalf("got %q", got)
	}
}

// Parse already folds a repeated key into one member; a hand-built object can still hold both.
func TestABuiltObjectWithARepeatedKeyActsOnTheLastOne(t *testing.T) {
	v := NewObject(
		Member{Key: "a", Val: NewString("a much longer first value")},
		Member{Key: "b", Val: NewString("b")},
		Member{Key: "a", Val: NewString("last")},
	)
	if got := v.Get("a").Str; got != "last" {
		t.Fatalf("Get = %q", got)
	}
	if got := string(v.Encode()); got != `{"a":"last","b":"b"}` {
		t.Fatalf("Encode = %s", got)
	}
	path, s, _ := v.LongestString()
	if s != "last" {
		t.Fatalf("longest = %v %q; the shadowed value is never sent", path, s)
	}
	if got := string(v.WithString(path, "la").Encode()); got != `{"a":"la","b":"b"}` {
		t.Fatalf("WithString = %s", got)
	}
	v.Set("a", NewString("set"))
	if got := string(v.Encode()); got != `{"a":"set","b":"b"}` {
		t.Fatalf("after Set = %s", got)
	}
}
