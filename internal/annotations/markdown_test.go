package annotations

import (
	"strings"
	"testing"
)

func TestSafeMarkdownAndLiteralPlainText(t *testing.T) {
	source := "# Hello\n\n**bold** and [click](https://example.test/ok) ![private](https://example.test/tracker.png)\n\n<script>alert(1)</script>\n\n[bad](javascript:alert%281%29)\n\n<iframe src='https://example.test'></iframe>\n\n`code`"
	html, plain, err := Render(source, "markdown")
	if err != nil || !strings.Contains(html, "<strong>bold</strong>") || !strings.Contains(plain, "bold") || !strings.Contains(html, `rel="noopener noreferrer"`) {
		t.Fatalf("render: %s %s %v", html, plain, err)
	}
	for _, bad := range []string{"<img", "<script", "<iframe", `href="javascript:`, `src=`, "tracker.png"} {
		if strings.Contains(html, bad) {
			t.Fatalf("unsafe output %q: %s", bad, html)
		}
	}
	literal, readable, err := Render("<img src=x> **literal**", "plain")
	if err != nil || strings.Contains(literal, "<img") || strings.Contains(literal, "<strong>") || readable != "<img src=x> **literal**" {
		t.Fatalf("plain not literal: %s %q %v", literal, readable, err)
	}
}
func TestMarkdownURLAndInputBoundaries(t *testing.T) {
	for _, uri := range []string{"javascript:alert(1)", "data:text/html,hi", "file:///tmp/x", "wails://command", "//example.test/x", "/api/v1/counter"} {
		html, _, err := Render("[bad]("+uri+")", "markdown")
		if err != nil || strings.Contains(html, `href=`) {
			t.Fatalf("unsafe URI %s: %s %v", uri, html, err)
		}
	}
	for _, source := range []string{string([]byte{0xff}), "a\x00b", strings.Repeat("x", 65537)} {
		if _, _, err := Render(source, "markdown"); err == nil {
			t.Fatal("invalid source accepted")
		}
	}
	if _, _, err := Render("x", "html"); err == nil {
		t.Fatal("HTML format accepted")
	}
}
