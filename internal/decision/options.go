package decision

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Options are the backend flags; zero values mean unset, so env vars and backend defaults apply.
type Options struct {
	Backend        string
	Model          string
	TimeoutSeconds int
	Verbose        bool
}

var optionFlag = regexp.MustCompile(`(?s)^--(backend|model|timeout)=(.*)$`)

// Consume takes one argument. It returns false when arg is not one of these flags, and a
// UsageError for one of them with a bad value.
func (o *Options) Consume(arg string) (bool, error) {
	if arg == "--verbose" {
		o.Verbose = true
		return true, nil
	}
	m := optionFlag.FindStringSubmatch(arg)
	if m == nil {
		return false, nil
	}
	value := m[2]
	switch m[1] {
	case "backend":
		if !isBackend(value) {
			return true, usage("--backend must be " + strings.Join(Backends, " or "))
		}
		o.Backend = value
	case "model":
		if value == "" {
			return true, usage("--model needs a name")
		}
		o.Model = value
	case "timeout":
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || strings.TrimLeft(value, "0123456789") != "" {
			return true, usage("--timeout needs a positive whole number of seconds")
		}
		o.TimeoutSeconds = n
	}
	return true, nil
}

// Settings applies the options over the environment.
func (o *Options) Settings(getenv func(string) string) (*Settings, error) {
	return Configure(getenv, o.Backend, o.Model, time.Duration(o.TimeoutSeconds)*time.Second)
}
