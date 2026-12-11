package cli

func help() string {
	return `Ask a model a yes/no, pick-one or score question about piped text, and print its answer.
By default: one yes/no question, with piped stdin as the state it judges (plain text); with
nothing piped the model answers from general knowledge. It prints ` + "`true` or `false`" + ` (yes when
the model's noul is 0.5 or more). --input=json takes a full System One request instead: yes/no
(noul), pick-one (choice) or a level on a rubric (score), and answers in JSON.

Usage:
  decide [flags] <yes/no question> [< state.txt]     prints true or false
  decide [flags]                                     in a terminal: prompts for the question
  decide --input=json [flags] < request.json         prints the response JSON

  --output=bool|json  bool (default for a question) or json, the full response; the answer's
                      id is "ask". --input=json always answers in json.
  Unquoted words are joined into one question; quote it when it holds shell characters (?, *, !).
  --  ends the flags: every argument after it is part of the question, even one starting with -.

Request (--input=json, stdin) — a System One request body; a request without ` + "`model`" + ` gets
--model / DECIDE_MODEL / the backend's default:
  {"state": <string|object|array>,
   "questions": {"<id>": {"type": "noul|choice|score", "instructions": "...", "criteria": ...}},
   "model": "jev-latest"}
  choice criteria: {"<option key>": "<description>", ...}; score criteria: ["<lowest level>", ...].

JSON response (stdout, exit 0), then a newline — the API's body byte-for-byte:
  {"model": "jev-latest",
   "answers": {"<id>": {"type": "noul", "noul": 0.95}},
   "usage": {"input_tokens": 283, "output_tokens": 23}}
  A noul is a measured probability of yes; choice and score answers add per-option
  "probabilities", and a score is the probability-weighted level (2.2 = between levels 2
  and 3), with a "legend" of level names.
  "truncated": true is added when the state's longest string had to be cut to fit the
  model's context (75%, then 50%, then 25%); otherwise the call fails, never skips.

Exit codes — anything non-zero means "no answers, fall back":
  0  answers on stdout
  1  usage, no question, or invalid request (nothing was sent)
  2  backend failure: no key, no backend reachable, a backend not built yet, network/timeout,
     non-2xx, bad response; the reason is on stderr, stdout is empty

--backend  auto (default), claude, claude-api, claude-cli, typesafe or ollama; env DECIDE_BACKEND.
           claude, claude-api and claude-cli are not built yet: they exit 2.
--model    model name sent when the request names none; env DECIDE_MODEL.
           Default jev-latest on typesafe, tev1:4b on ollama.
--timeout  total seconds for the call (default 20 on typesafe, 120 on ollama).
--verbose  say on stderr which backend auto resolved to, and why.
--version  print the version.

auto picks typesafe when TYPESAFE_API_KEY is set in the environment, else ollama if it answers
at $DECIDE_OLLAMA_URL, else exits 2. typesafe posts to https://api.typesafe.ai/v1/systemone.
ollama posts to $DECIDE_OLLAMA_URL/systemone (default http://localhost:11434/v1) with no auth;
the model must have Ollama's ` + "`decision`" + ` capability. A flag beats its env var.

Keys: typesafe reads TYPESAFE_API_KEY from the environment only. The key travels in the
request's Authorization header, never in argv, and is never printed.

typesafe sends the state to api.typesafe.ai, an outside API; on ollama it stays on the Ollama
host. When stderr is a terminal, decide names the backend there first.`
}
