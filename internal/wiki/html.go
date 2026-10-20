package wiki

import (
	"bytes"

	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/renderer/html"
)

// RenderHTML renders reviewed page body text without enabling raw HTML.
func RenderHTML(body string) (string, error) {
	var output bytes.Buffer
	source := []byte(body)
	document := parser.New(parser.WithExtensions(extension.GFMParser)).Parse(source)
	if err := html.New(html.WithExtensions(extension.GFMHTMLRenderer)).Render(&output, source, document); err != nil {
		return "", err
	}
	return output.String(), nil
}
