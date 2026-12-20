package spec

import _ "embed"

//go:embed grammar.md
var grammarMarkdown string

// GrammarReference returns the embedded concise .choreo DSL syntax and diagnostic reference.
func GrammarReference() string {
	return grammarMarkdown
}
