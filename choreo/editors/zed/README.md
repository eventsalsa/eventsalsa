# Eventsalsa Choreo for Zed

Syntax highlighting, outline navigation, go-to-definition, live linting, completion, and formatting for `.choreo` Event Storming specifications inside [Zed](https://zed.dev).

## Prerequisites

Install the `choreo` CLI binary (which ships the `choreo lsp` language server with zero external dependencies):

```bash
go install eventsalsa.dev/choreo/cmd/choreo@latest
```

Make sure `choreo` is on your `PATH` (or `$GOPATH/bin` / `$HOME/go/bin`). When `choreo` is not installed locally, the extension automatically checks GitHub Releases on `eventsalsa/eventsalsa` and downloads the matching `choreo` archive if available for your platform.

## Install as a Zed Dev Extension

1. Open Zed and run `zed: install dev extension` from the command palette.
2. Select this directory (`choreo/editors/zed`).
3. Open any `.choreo` file (for example [`choreo/examples/with-event-sourcing/specs/ordering.choreo`](../../examples/with-event-sourcing/specs/ordering.choreo)).

## Enable Semantic Tokens (Optional)

`choreo lsp` emits `textDocument/semanticTokens/full` highlights for `frozen` events (`readonly`), `deprecated` contracts (`deprecated`), and `@pii`/`@blind_index` fields (`modification`). Add to your Zed `settings.json`:

```json
{
  "languages": {
    "Choreo": {
      "semantic_tokens": "combined"
    }
  }
}
```

## Custom Binary Path (Optional)

```json
{
  "lsp": {
    "choreo-lsp": {
      "binary": {
        "path": "/path/to/choreo",
        "arguments": ["lsp"]
      }
    }
  }
}
```
