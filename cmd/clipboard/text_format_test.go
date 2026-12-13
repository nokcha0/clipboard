package main

import (
	"strings"
	"testing"
)

func TestDetectTextFormat(t *testing.T) {
	cases := []struct{ text, want string }{
		{"A short note.\nSecond line.", "plain"},
		{"# Notes\n\n- **First**\n- Second", "markdown"},
		{"A | B\n--- | ---\n1 | 2", "markdown"},
		{"```go\nfmt.Println(42)\n```\n\nSome explanation.", "markdown"},
		{"```go\r\nfmt.Println(42)\r\n```", "code"},
		{`{"name":"Clipboard"}`, "code"},
		{"def main():\n    print(42)", "code"},
	}
	for _, test := range cases {
		if got := detectTextFormat(test.text); got != test.want {
			t.Errorf("detectTextFormat(%q) = %q, want %q", test.text, got, test.want)
		}
	}
}

func TestMarkdownOmitsRawHTMLAndUnsafeLinks(t *testing.T) {
	html, err := renderMarkdown("# Title\n\n<script>alert(1)</script>\n\n[bad](javascript:alert%281%29)")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "<h1>Title</h1>") || strings.Contains(html, "<script>") || strings.Contains(html, "javascript:") {
		t.Fatalf("unexpected rendered Markdown: %s", html)
	}
}

func TestCodeViewHighlightsAndNumbersSourceLines(t *testing.T) {
	code := "func main() {\n\tprintln(\"<script>\")\n}"
	html := renderCode(code, "", "main.go")
	for _, want := range []string{`class="ln">1`, `class="ln">2`, `class="ln">3`, `class="kd">func`, `&lt;script&gt;`} {
		if !strings.Contains(html, want) {
			t.Errorf("rendered source is missing %q: %s", want, html)
		}
	}
	if strings.Contains(html, "<script>") {
		t.Fatal("source code was not escaped")
	}
}

func TestFileTextFormat(t *testing.T) {
	if got := fileTextFormat("script.py", "application/octet-stream"); got != "code" {
		t.Errorf("source file format = %q, want code", got)
	}
	if got := fileTextFormat("notes.md", "text/plain"); got != "markdown" {
		t.Errorf("Markdown file format = %q, want markdown", got)
	}
	if got := fileTextFormat("photo.png", "image/png"); got != "" {
		t.Errorf("image file should not be rendered as text, got %q", got)
	}
}
