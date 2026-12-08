# subtitler

[راهنمای فارسی](README.fa.md)

`subtitler` translates SRT subtitle text through an OpenAI-compatible chat completions endpoint. It copies index and timestamp lines verbatim, keeps blocks in source order, and passes malformed blocks through. Output uses LF line endings, with no BOM and one blank line between blocks.

## Install

From this checkout, with Go 1.25 or newer:

```sh
go install .
```

Run `make build` (or `go build .`) to build the binary in this directory. Run `make test` (or `go test ./...`) to run the tests.

## Flags and configuration

| Flag | What it does | Default |
| --- | --- | --- |
| `-in file.srt` | Input subtitle file | Required |
| `-out file.srt` | Output subtitle file | `<input-basename>.<to>.srt` beside the input |
| `-from lang` | Source language | `auto` |
| `-to lang` | Target language, e.g. `fa` | Required |
| `-batch n` | Subtitle blocks per request | `30` |
| `-concurrency n` | Maximum parallel requests | `4` |
| `-base-url URL` | API base URL; override with `SUBT_BASE_URL` | `https://openrouter.ai/api/v1` |
| `-api-key KEY` | Bearer token; reads `SUBT_API_KEY`, then `OPENROUTER_API_KEY` within each configuration source | Prompt if unset |
| `-model NAME` | Model; override with `SUBT_MODEL` | `deepseek/deepseek-v4.1-flash-1017` |
| `-verbose` | Log completed batches | Off |
| `-fresh` | Ignore the existing checkpoint | Off |

Configuration priority is command-line flags, environment variables, `.env` in the current directory, then defaults. To use a file, copy `.env.example` to `.env` and edit it. Blank values fall through to the next available value. The tool appends `/chat/completions` to the base URL.

When a translation needs an API request and no key is configured, the tool prompts in the terminal. The key is hidden as you type and is used only for that run. For automation, set `SUBT_API_KEY`. Use `-api-key=` for endpoints that don't require authentication.

Completed batches are saved to `<out>.progress.json`, keyed by the block's 1-based position in the file. Press Ctrl+C to flush progress and exit. Run the same command again to resume. Resume checks the source block count, so use `-fresh` after editing the input or changing translation settings.

## Examples

OpenRouter:

```sh
subtitler -in movie.srt -to fa
```

OpenAI:

```sh
SUBT_API_KEY="$OPENAI_API_KEY" subtitler -in movie.srt -to es -base-url https://api.openai.com/v1 -model gpt-4o-mini
```

Ollama (local):

```sh
subtitler -in movie.srt -to de -base-url http://localhost:11434/v1 -api-key= -model llama3.1
```

Use an installed Ollama model, replacing `llama3.1` if needed. In PowerShell, set environment variables with `$env:NAME = "value"` before running the command.

## Troubleshooting

- If the model skips, repeats, or reorders markers, or the provider limits request or response length, try `-batch 10`. The tool retries a failed batch after 1, 2, 4, and 8 seconds, then splits it in half. A single subtitle gets two attempts before the tool reports its position and stops.
- For HTTP 429, try `-concurrency 1`. For 401 or 403, check the API key and model access. For 404, check the base URL and model name.
- For a checkpoint write error, verify that the output directory exists and is writable.
