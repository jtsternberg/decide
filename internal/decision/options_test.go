package decision

import (
	"errors"
	"testing"
)

func TestConsumesTheBackendFlagsAndLeavesOthers(t *testing.T) {
	var o Options
	for _, arg := range []string{"--backend=ollama", "--model=tev1:4b", "--timeout=30"} {
		if ok, err := o.Consume(arg); !ok || err != nil {
			t.Fatalf("Consume(%s) = %v, %v", arg, ok, err)
		}
	}
	if ok, err := (&Options{}).Consume("--backend=claude"); !ok || err != nil {
		t.Fatalf("claude is a backend name: %v, %v", ok, err)
	}
	if ok, _ := o.Consume("--json"); ok {
		t.Fatal("--json is not an option flag")
	}
	if o.Backend != "ollama" || o.Model != "tev1:4b" || o.TimeoutSeconds != 30 {
		t.Fatalf("options = %+v", o)
	}
}

func TestUnsetFlagsStayZeroSoEnvAndBackendDefaultsApply(t *testing.T) {
	var o Options
	if o != (Options{}) || o.Verbose {
		t.Fatalf("options = %+v", o)
	}
}

func TestVerboseIsASharedFlag(t *testing.T) {
	var o Options
	if ok, err := o.Consume("--verbose"); !ok || err != nil || !o.Verbose {
		t.Fatalf("--verbose: %v, %v, %+v", ok, err, o)
	}
}

func TestBadValuesAreRejected(t *testing.T) {
	for name, arg := range map[string]string{
		"timeout not a number": "--timeout=abc",
		"timeout zero":         "--timeout=0",
		"timeout signed":       "--timeout=+5",
		"unknown backend":      "--backend=nope",
		"empty model":          "--model=",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := (&Options{}).Consume(arg)
			var u *UsageError
			if !errors.As(err, &u) {
				t.Fatalf("Consume(%s) err = %v, want a UsageError", arg, err)
			}
		})
	}
}
