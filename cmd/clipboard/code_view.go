package main

import (
	"bytes"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
)

const (
	textViewLimit  = 256 << 10
	highlightLimit = 64 << 10
)

var (
	codeHTML      = html.New(html.WithClasses(true), html.WithLineNumbers(true))
	codeStyle     = chroma.MustNewStyle("clipboard", nil)
	codeLanguages = []struct {
		name string
		hint *regexp.Regexp
	}{
		{"go", regexp.MustCompile(`(?m)^[ \t]*(?:package[ \t]+\w+|func[ \t]+[\w(])`)},
		{"python", regexp.MustCompile(`(?m)^[ \t]*(?:async[ \t]+def|def|from)[ \t]+\w+|^[ \t]*print\(`)},
		{"javascript", regexp.MustCompile(`(?m)^[ \t]*(?:(?:async[ \t]+)?function|const|let)[ \t]+\w+|console\.\w+\(`)},
		{"sql", regexp.MustCompile(`(?im)^[ \t]*(?:select\b.*\bfrom|insert[ \t]+into|create[ \t]+table|update\b.*\bset)\b`)},
		{"html", regexp.MustCompile(`(?im)^[ \t]*<(?:!doctype html|[a-z][\w-]*(?:\s|>|/>))`)},
	}
)

func fileTextFormat(name, mime string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return "markdown"
	}
	if lexer := lexers.Match(name); lexer != nil && !strings.EqualFold(lexer.Config().Name, "plaintext") {
		return "code"
	}
	if strings.HasPrefix(mime, "text/") || strings.HasSuffix(mime, "+xml") ||
		mime == "application/json" || mime == "application/xml" {
		return "plain"
	}
	return ""
}

func sourceLexer(text, language, filename string) chroma.Lexer {
	if language != "" {
		if lexer := lexers.Get(language); lexer != nil {
			return lexer
		}
	}
	if filename != "" {
		if lexer := lexers.Match(filename); lexer != nil {
			return lexer
		}
	}
	if isJSONCode(text) {
		return lexers.Get("json")
	}
	for _, candidate := range codeLanguages {
		if candidate.hint.MatchString(text) {
			return lexers.Get(candidate.name)
		}
	}
	return lexers.Analyse(text)
}

func renderCode(text, language, filename string) string {
	lexer := lexers.Fallback
	if len(text) <= highlightLimit {
		if detected := sourceLexer(text, language, filename); detected != nil {
			lexer = detected
		}
	}
	// Keep line numbers even when there is no known language or the lexer rejects the input.
	tokens, err := lexer.Tokenise(nil, text)
	if err != nil {
		tokens = chroma.Literator(chroma.Token{Type: chroma.Text, Value: text})
	}
	var result bytes.Buffer
	_ = codeHTML.Format(&result, codeStyle, tokens)
	return result.String()
}
