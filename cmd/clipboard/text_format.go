package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

var (
	markdown     = goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.TaskList))
	markdownHint = regexp.MustCompile(`(?m)^[ ]{0,3}(?:#{1,6}[ \t]+|>[ \t]+|[-+*][ \t]+|\d+[.)][ \t]+|` +
		"```|~~~" + `)|^[ \t]*(?:---+|===+)[ \t]*$|^[ \t]*\|?[ \t]*:?-+:?[ \t]*\|[ \t]*:?-+|` +
		`\[[^\]\n]+\]\([^)\n]+\)|\*\*[^*\n]+\*\*|__[^_\n]+__|~~[^~\n]+~~|` + "`[^`\n]+`")
	codeHint = regexp.MustCompile(`(?m)^\s*(?:#!\S|(?:package|import|from|let|const|var|func|def|class|function|async def|async function)\s+[\w{"']|` +
		`(?:if|while|for|switch)\s*\(|(?:console\.\w+|print|fmt\.\w+)\(|(?:SELECT|INSERT INTO|CREATE TABLE|UPDATE)\s+\S|</?\w+[^>]*>)`)
	fence = regexp.MustCompile("^(?:`{3,}|~{3,})")
)

func fencedCode(text string) (source, language string, found bool) {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(strings.Trim(normalized, " \t\n"), "\n")
	marker := fence.FindString(lines[0])
	if len(lines) < 3 || marker == "" || strings.Contains(strings.TrimPrefix(lines[0], marker), marker[:1]) {
		return "", "", false
	}
	for i, line := range lines[1:] {
		end, closing := strings.CutPrefix(strings.TrimSpace(line), marker)
		if closing && strings.Trim(end, marker[:1]) == "" {
			if i != len(lines)-2 {
				return "", "", false
			}
			info := strings.Fields(strings.TrimPrefix(lines[0], marker))
			if len(info) > 0 {
				language = info[0]
			}
			return strings.Join(lines[1:len(lines)-1], "\n"), language, true
		}
	}
	return "", "", false
}

func detectTextFormat(text string) string {
	if _, _, fenced := fencedCode(text); fenced {
		return "code"
	}
	if isJSONCode(text) {
		return "code"
	}
	if markdownHint.MatchString(text) {
		return "markdown"
	}
	if codeHint.MatchString(text) {
		return "code"
	}
	return "plain"
}

func isJSONCode(text string) bool {
	trimmed := strings.TrimSpace(text)
	return (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && json.Valid([]byte(trimmed))
}

func renderMarkdown(text string) (string, error) {
	var result bytes.Buffer
	// Goldmark leaves raw HTML and dangerous link schemes disabled by default.
	err := markdown.Convert([]byte(text), &result)
	return result.String(), err
}
