package annotations

import (
	"bytes"
	"errors"
	"fmt"
	stdhtml "html"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

type safeMedia struct{}

var ErrInvalidInput = errors.New("invalid comment input")

func (safeMedia) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(ast.KindImage, func(w util.BufWriter, source []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			_, err := w.WriteString("[Image blocked: " + stdhtml.EscapeString(string(n.Text(source))) + "]")
			return ast.WalkSkipChildren, err
		}
		return ast.WalkContinue, nil
	})
	r.Register(ast.KindLink, func(w util.BufWriter, source []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		link, ok := n.(*ast.Link)
		if !ok {
			return ast.WalkContinue, nil
		}
		destination := string(link.Destination)
		u, err := url.Parse(destination)
		allowed := err == nil && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "mailto")
		tag := "span"
		if allowed {
			tag = "a"
		}
		var output string
		if !entering {
			output = "</" + tag + ">"
		} else if allowed {
			output = `<a rel="noopener noreferrer" target="_blank" href="` + stdhtml.EscapeString(destination) + `">`
		} else {
			output = "<span>"
		}
		_, err = w.WriteString(output)
		return ast.WalkContinue, err
	})
}

var markdown = goldmark.New(goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(safeMedia{}, 100))))

// Render never enables raw HTML or remote image nodes.
func Render(source, format string) (html, readable string, err error) {
	if !utf8.ValidString(source) || len(source) > 65536 || strings.ContainsRune(source, 0) {
		return "", "", fmt.Errorf("%w: comment must contain at most 64 KiB of valid UTF-8", ErrInvalidInput)
	}
	if format == "plain" {
		return "<pre>" + stdhtml.EscapeString(source) + "</pre>", source, nil
	}
	if format != "markdown" {
		return "", "", fmt.Errorf("%w: comment format must be plain or markdown", ErrInvalidInput)
	}
	data := []byte(source)
	node := markdown.Parser().Parse(text.NewReader(data))
	var out bytes.Buffer
	if err := markdown.Renderer().Render(&out, data, node); err != nil {
		return "", "", err
	}
	var plain strings.Builder
	err = ast.Walk(node, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Text:
			plain.Write(n.Segment.Value(data))
			plain.WriteByte(' ')
		case *ast.String:
			plain.Write(n.Value)
			plain.WriteByte(' ')
		case *ast.CodeBlock:
			for i := 0; i < n.Lines().Len(); i++ {
				line := n.Lines().At(i)
				plain.Write(line.Value(data))
			}
		case *ast.FencedCodeBlock:
			for i := 0; i < n.Lines().Len(); i++ {
				line := n.Lines().At(i)
				plain.Write(line.Value(data))
			}
		}
		return ast.WalkContinue, nil
	})
	return out.String(), plain.String(), err
}
