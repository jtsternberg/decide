// Package cli is decide's command line: flags, the two input modes, output and exit codes.
package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/jtsternberg/decide/internal/decision"
	"github.com/jtsternberg/decide/internal/ojson"
)

const (
	ExitOK      = 0
	ExitUsage   = 1
	ExitFailure = 2
)

// Env is everything Run reads from the process, so tests can supply their own.
type Env struct {
	Args      []string // without the program name
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
	StdinTTY  bool
	StderrTTY bool
	Getenv    func(string) string
	Version   string
	// TypesafeURL replaces the TypeSafe endpoint when set; tests point it at a stub server.
	TypesafeURL string
}

func Run(env Env) int {
	fail := func(code int, msg string) int {
		fmt.Fprintf(env.Stderr, "decide: %s\n", msg)
		return code
	}
	failErr := func(err error) int {
		var u *decision.UsageError
		if errors.As(err, &u) {
			return fail(ExitUsage, err.Error())
		}
		return fail(ExitFailure, err.Error())
	}

	var options decision.Options
	jsonInput := false
	output := ""
	var words []string
	flags := true
	for _, arg := range env.Args {
		if !flags {
			words = append(words, arg)
			continue
		}
		switch {
		case arg == "--":
			flags = false
			continue
		case arg == "--help" || arg == "-h":
			fmt.Fprintln(env.Stdout, help())
			return ExitOK
		case arg == "--version":
			fmt.Fprintf(env.Stdout, "decide %s\n", env.Version)
			return ExitOK
		case arg == "--input=json":
			jsonInput = true
			continue
		case strings.HasPrefix(arg, "--output="):
			output = strings.TrimPrefix(arg, "--output=")
			if output != "bool" && output != "json" {
				return fail(ExitUsage, "--output must be bool or json")
			}
			continue
		case !strings.HasPrefix(arg, "-") || strings.Trim(arg, " \t\n\r\x00\x0B") == "":
			words = append(words, arg)
			continue
		}
		ok, err := options.Consume(arg)
		if err != nil {
			return failErr(err)
		}
		if !ok {
			return fail(ExitUsage, fmt.Sprintf("unknown argument '%s' (see --help)", arg))
		}
	}

	var request *ojson.Value
	if jsonInput {
		if len(words) > 0 {
			return fail(ExitUsage, "--input=json reads the whole request from stdin, so it takes no question")
		}
		if output == "bool" {
			return fail(ExitUsage, "--input=json can ask several questions, so it answers in json only")
		}
		// Run bare, the read below waits silently on the terminal; the hint goes to stderr so stdout stays pure JSON.
		if env.StdinTTY {
			fmt.Fprintln(env.Stderr, "decide: reading a JSON request from stdin — paste it, then press Ctrl+D (Ctrl+C to quit, --help for the format).")
		}
		raw, err := io.ReadAll(env.Stdin)
		if err != nil {
			return fail(ExitUsage, "could not read stdin: "+err.Error())
		}
		request, err = ojson.Parse(raw)
		if err != nil || request.Kind != ojson.Object {
			return fail(ExitUsage, `stdin must be a JSON object: {"state": ..., "questions": {...}}`)
		}
	} else {
		if len(words) == 0 {
			if !env.StdinTTY {
				return fail(ExitUsage, `needs a question: decide "<yes/no question>" < state, or --input=json < request.json`)
			}
			fmt.Fprint(env.Stderr, "question: ")
			line, _ := bufio.NewReader(env.Stdin).ReadString('\n')
			words = []string{line}
		}
		// On a terminal there is no piped state, and reading one would wait silently.
		state := ""
		if !env.StdinTTY {
			raw, err := io.ReadAll(env.Stdin)
			if err != nil {
				return fail(ExitUsage, "could not read stdin: "+err.Error())
			}
			if !utf8.Valid(raw) {
				return fail(ExitUsage, "the piped state is not valid UTF-8")
			}
			state = string(raw)
		}
		var err error
		if request, err = decision.BuildAsk(strings.Join(words, " "), state); err != nil {
			return failErr(err)
		}
	}

	settings, err := options.Settings(env.Getenv)
	if err != nil {
		return failErr(err)
	}
	if env.TypesafeURL != "" {
		settings = settings.WithTypesafeURL(env.TypesafeURL)
	}
	// Reject a bad request before resolving auto, which may probe Ollama: exit 1 means nothing was sent.
	if err := decision.Validate(request); err != nil {
		return failErr(err)
	}
	client, err := settings.Resolve()
	if err != nil {
		return failErr(err)
	}
	if options.Verbose && client.SelectionNote() != "" {
		fmt.Fprintf(env.Stderr, "decide: %s\n", client.SelectionNote())
	}
	// A person at a terminal sees where the text is going; a script's stderr stays quiet.
	if !options.Verbose && env.StderrTTY {
		fmt.Fprintf(env.Stderr, "decide: → %s (%s)\n", client.Backend(), client.Model())
	}

	response, err := client.AskJSON(request)
	if err != nil {
		return failErr(err)
	}
	if !jsonInput && output != "json" {
		yes, err := client.Verdict(response)
		if err != nil {
			return failErr(err)
		}
		response = []byte(fmt.Sprint(yes))
	}
	env.Stdout.Write(append(response, '\n'))
	return ExitOK
}
