# Choreo Sublime Syntax (`bat`, `delta`, Sublime Text)

`choreo.sublime-syntax` provides `.choreo` syntax highlighting for Sublime Text and for CLI tools backed by `syntect` (`bat` and `git-delta` / `delta`).

## `bat` and `delta` (CLI diffs)

`delta` reads `bat`'s compiled syntax cache, so install `bat`, drop `choreo.sublime-syntax` into `bat`'s `syntaxes/` directory, and rebuild the cache (on Debian/Ubuntu, `bat` may be installed as `batcat`):

```sh
BAT_BIN="$(command -v bat || command -v batcat)"
SYNTAX_DIR="$("$BAT_BIN" --config-dir)/syntaxes"
mkdir -p "$SYNTAX_DIR"
curl -fsSL \
  https://raw.githubusercontent.com/eventsalsa/eventsalsa/main/choreo/editors/sublime/choreo.sublime-syntax \
  -o "$SYNTAX_DIR/choreo.sublime-syntax"
"$BAT_BIN" cache --build
"$BAT_BIN" --list-languages | grep -i choreo
delta --list-languages | grep -i choreo   # when delta is installed
```

After rebuilding the cache, `git -c core.pager=delta diff ... -- specs/` highlights `.choreo` files automatically with no extra flags.

## Sublime Text

Copy `choreo.sublime-syntax` into your Sublime Text `Packages/User/` directory (`Preferences -> Browse Packages...`).

## Grammar Parity

Keep `.choreo` syntax updates aligned across all three highlighters in this repository:

- `choreo/editors/tree-sitter-choreo/` (Tree-sitter & Zed)
- `docs/src/syntax/choreo.tmLanguage.json` (TextMate / docs)
- `choreo/editors/sublime/choreo.sublime-syntax` (Sublime Text / `bat` / `delta`)
