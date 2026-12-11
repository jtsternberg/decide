# decide

Ask a model a yes/no, pick-one or score question about some text, from the shell, and get a typed answer back.

```bash
if [ "$(decide "Does this message ask us to wait before shipping?" < message.txt)" = true ]; then
  echo "possible hold"
fi
```

`decide` sends a *state* (your text) and typed questions to a [System One](https://docs.typesafe.ai/api.md) style backend and prints the answers: `true`/`false` for one question, or the full JSON response for several. A script gets a judgment call without writing a prompt, parsing prose or handling a key on the command line.

It is a single static binary with no dependencies.

## Install

Download a binary from the [latest release](https://github.com/jtsternberg/decide/releases/latest) and check it against `SHA256SUMS`:

```bash
curl -fsSLO https://github.com/jtsternberg/decide/releases/latest/download/decide-darwin-arm64
curl -fsSLO https://github.com/jtsternberg/decide/releases/latest/download/SHA256SUMS
shasum -a 256 -c SHA256SUMS --ignore-missing
chmod +x decide-darwin-arm64 && mv decide-darwin-arm64 /usr/local/bin/decide
```

Builds are published for `darwin-arm64` and `linux-amd64`. On other platforms, build from source with Go 1.24 or newer: `go install github.com/jtsternberg/decide/cmd/decide@latest`.

## Usage

### One yes/no question (the default)

```bash
decide "Is this note about cooking?" < note.txt          # prints true or false
decide "Is water wet?" < /dev/null                      # no state: general knowledge
decide --output=json "Is this note about cooking?" < note.txt
```

- The arguments that are not flags are joined into one question, and piped stdin is the state, as plain text. Quote the question: shells treat an unquoted `?` or `*` as a glob.
- `true` means the model's yes-probability (`noul`) is **0.5 or more**. When a wrong yes and a wrong no cost different amounts, take the number with `--output=json` (the answer's id is `ask`) and apply your own cutoff.
- With no state, redirect from `/dev/null`. A stdin that is not a terminal and never closes leaves `decide` waiting for state.
- `--` ends the flags, so a question can start with `-`.
- Run in a terminal with no question, it prompts `question:`. Without a terminal it exits 1 instead.

### Typed questions (`--input=json`)

Several independent questions over the same text go in one request, which is cheaper and faster than several calls:

```bash
decide --input=json <<'JSON'
{
  "state": {"review": "The soup arrived cold and the bread was stale, but the staff were lovely."},
  "questions": {
    "complaint": {"type": "noul",   "instructions": "Does `review` contain a complaint?"},
    "topic":     {"type": "choice", "instructions": "What is `review` mostly about?",
                  "criteria": {"food": "the food", "service": "the staff or service", "other": "anything else"}},
    "severity":  {"type": "score",  "instructions": "How unhappy is the writer of `review`?",
                  "criteria": ["happy", "mixed", "unhappy", "furious"]}
  }
}
JSON
```

```json
{"model": "jev-latest",
 "answers": {"complaint": {"type": "noul", "noul": 0.97}, "topic": {"type": "choice", "choice": "food", "probabilities": {...}}, ...},
 "usage": {"input_tokens": 283, "output_tokens": 23}}
```

- `noul`: yes/no; `criteria`, when given, says what yes and no mean. The answer is a probability of yes.
- `choice`: pick one key from `criteria` (`{"<key>": "<description>"}`); answers add per-option `probabilities`.
- `score`: rate on a rubric; `criteria` lists levels **lowest first**. The answer is the probability-weighted level as a decimal (2.2 sits between levels 2 and 3), with per-level `probabilities` and a `legend`. Round it or threshold it; do not compare it with `==`.
- `state` can be a string, an object or an array. A request without `model` gets `--model`, `DECIDE_MODEL` or the backend's default.
- The response is the API's body byte-for-byte, then a newline. If the state had to be cut to fit the model's context (its longest string to 75%, then 50%, then 25%), the response starts with `"truncated": true`; if it still does not fit, the call fails.

`decide --help` prints the full contract.

## Backends

| Backend | Where the text goes | Key | Default model | Default timeout |
|---|---|---|---|---|
| `typesafe` | **an outside API**: TypeSafe at `api.typesafe.ai` | `TYPESAFE_API_KEY` | `jev-latest` | 20 s |
| `ollama` | **stays local**: your Ollama server, `$DECIDE_OLLAMA_URL` (default `http://localhost:11434/v1`) | none | `tev1:4b` | 120 s |
| `claude`, `claude-api`, `claude-cli` | not built yet: exits 2 with a "not built yet" message | | | |

The default, `auto`, picks `typesafe` when `TYPESAFE_API_KEY` is set, else `ollama` if a server answers at `$DECIDE_OLLAMA_URL`, else exits 2. `--verbose` prints which one it chose and why. Force one with `--backend=` or `DECIDE_BACKEND`; a flag beats its env var. The Ollama model must have Ollama's `decision` capability.

Pick the backend by where the text may go. `decide` sends the state exactly as given, so never pipe in secrets or personal data you would not send to that service. When stderr is a terminal, `decide` names the backend it is about to use.

Keys are read from the environment only. The key travels in the request's `Authorization` header, never in a process's argv, and never appears in output or error messages.

The `claude*` backends exit **2**, not 1: the request is valid and a script written for them should take its "model unavailable, fall back" path, not treat its own invocation as broken.

## Flags and environment

| Flag | Env | Meaning |
|---|---|---|
| `--input=json` | | read a full request from stdin; answers in JSON |
| `--output=bool\|json` | | for a question: `true`/`false` (default) or the full response |
| `--backend=` | `DECIDE_BACKEND` | `auto` (default), `typesafe`, `ollama`, `claude`, `claude-api`, `claude-cli` |
| `--model=` | `DECIDE_MODEL` | model sent when the request names none |
| `--timeout=` | | total seconds for the call |
| `--verbose` | | say on stderr which backend `auto` chose |
| `--version` | | print the version |
| | `DECIDE_OLLAMA_URL` | Ollama's base URL; requests go to `<url>/systemone` |
| | `TYPESAFE_API_KEY` | the TypeSafe key |

## Exit codes

Anything non-zero means "no answers, fall back".

| Exit | Meaning | stdout |
|---|---|---|
| 0 | answered | the answer, then a newline |
| 1 | usage error, no question, or an invalid request; nothing was sent | empty |
| 2 | backend failure: no key, no backend reachable, a backend not built yet, network error or timeout, non-2xx, an unusable response | empty; the reason is on stderr |

A script must have a path for exit 2, and must never read empty stdout as `false`:

```bash
if ! verdict=$(decide "Is this spam?" < message.txt 2>/dev/null); then
  verdict=unknown   # model unavailable: fall back, don't block
fi
```

## Behavior notes

- `auto` reads `TYPESAFE_API_KEY` from the environment only; there is no secrets-manager lookup, so a caller must export the key. Without it, `auto` uses Ollama if a server answers at `$DECIDE_OLLAMA_URL`, else exits 2.
- The `claude`, `claude-api` and `claude-cli` backends are not built yet: they exit 2 with a "not built yet" message.
- Input that is not valid UTF-8, piped state or a JSON request, exits 1.
- Numbers in a request are sent exactly as written (`0.20` stays `0.20`); responses are passed through byte-for-byte.
- A response body over 8 MiB is a failure (exit 2), and an HTTP redirect is reported as a failure, not followed.
- `--version` prints the version.

## Development

Standard library only. `go test ./...` runs everything against `httptest` stub servers; no test touches the network. `scripts/build.sh [version]` cross-compiles `dist/decide-darwin-arm64` and `dist/decide-linux-amd64` with `CGO_ENABLED=0`, plus `dist/SHA256SUMS`. Pushing a `v*` tag runs the tests, builds both binaries and attaches them with their checksums to the GitHub release.

## License

MIT. See [LICENSE](LICENSE).
