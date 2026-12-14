// Package xhtml converts the HTML that sites hand out in chapter bodies into clean XHTML that an
// EPUB may contain: known tags only, attributes trimmed, images pointed at local files.
package xhtml

import (
	"html"
	"regexp"
	"strings"
	"unicode"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Options tells the converter what to do with images.
type Options struct {
	// ResolveImage maps the original src to the href written into the XHTML. An empty result
	// drops the image.
	ResolveImage func(src string) string
	// OnImage is called for every image src that survived, so the caller can download it.
	OnImage func(src string)
}

// allowed lists the tags kept in the output. Anything else is unwrapped: its children stay, the
// element itself disappears, so no content is lost.
var allowed = map[string]bool{
	"p": true, "br": true, "hr": true,
	"em": true, "i": true, "strong": true, "b": true, "u": true, "s": true, "sub": true, "sup": true,
	"blockquote": true, "cite": true, "code": true, "pre": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"ul": true, "ol": true, "li": true,
	"table": true, "thead": true, "tbody": true, "tr": true, "td": true, "th": true,
	"img": true, "a": true,
}

// selfClosing are written as <tag/>.
var selfClosing = map[string]bool{"br": true, "hr": true, "img": true}

// blankParagraph matches a paragraph that holds nothing but whitespace: a text node with a line
// break in it turns into one, and an empty paragraph is not worth shipping.
var blankParagraph = regexp.MustCompile(`<p>[ \t\r\n\x{00a0}]*</p>`)

// blockTags end a line of plain text: a text dump keeps the paragraph breaks of the fragment.
var blockTags = map[string]bool{
	"p": true, "div": true, "section": true, "article": true, "blockquote": true,
	"li": true, "tr": true, "br": true, "hr": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
}

// dropped are removed with their whole subtree.
var dropped = map[string]bool{
	"script": true, "style": true, "iframe": true, "noscript": true, "form": true,
	"ins": true, "input": true, "button": true, "svg": true, "video": true, "audio": true,
}

// FromHTML converts an HTML fragment. It never fails: a fragment that does not parse comes back
// as escaped text.
func FromHTML(fragment string, options Options) string {
	// DataAtom has to name the context element too: ParseFragment refuses a node whose Data and
	// DataAtom disagree, and the fallback then flattens the whole chapter into one paragraph.
	nodes, err := xhtml.ParseFragment(strings.NewReader(fragment), &xhtml.Node{
		Type:     xhtml.ElementNode,
		Data:     "div",
		DataAtom: atom.Div,
	})
	if err != nil {
		return "<p>" + html.EscapeString(stripTags(fragment)) + "</p>"
	}

	var out strings.Builder
	for _, node := range nodes {
		if node.Type == xhtml.TextNode && strings.TrimSpace(node.Data) == "" {
			continue
		}
		writeNode(&out, node, options)
	}

	body := blankParagraph.ReplaceAllString(strings.TrimSpace(out.String()), "")
	if body == "" {
		text := strings.TrimSpace(stripTags(fragment))
		if text == "" {
			return ""
		}
		return "<p>" + html.EscapeString(text) + "</p>"
	}
	return body
}

func writeNode(out *strings.Builder, node *xhtml.Node, options Options) {
	switch node.Type {
	case xhtml.TextNode:
		out.WriteString(html.EscapeString(collapse(node.Data)))
		return
	case xhtml.ElementNode:
	default:
		return
	}

	tag := strings.ToLower(node.Data)
	if dropped[tag] {
		return
	}

	// A div is only a layout box; inside a novel body it means a paragraph - unless it already holds
	// paragraphs of its own, and then wrapping it again would nest <p> inside <p>.
	if tag == "div" || tag == "section" || tag == "article" {
		if hasBlockChild(node) {
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				writeNode(out, child, options)
			}
			return
		}
		out.WriteString("<p>")
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			if child.Type == xhtml.TextNode && strings.TrimSpace(child.Data) == "" {
				continue
			}
			writeNode(out, child, options)
		}
		out.WriteString("</p>")
		return
	}

	if !allowed[tag] {
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			writeNode(out, child, options)
		}
		return
	}

	if tag == "img" {
		// An image that cannot be resolved is left out whole: a bare <img/> is a broken reference
		// an EPUB validator rightly complains about.
		href, alt := resolveImage(node, options)
		if href == "" {
			return
		}
		out.WriteString(`<img src="` + html.EscapeString(href) + `" alt="` + html.EscapeString(alt) + `"/>`)
		return
	}

	out.WriteString("<" + tag)
	writeAttributes(out, tag, node, options)
	if selfClosing[tag] {
		out.WriteString("/>")
		return
	}
	out.WriteString(">")
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		writeNode(out, child, options)
	}
	out.WriteString("</" + tag + ">")
}

// resolveImage maps an <img> to the href written into the book and the alt text that goes with it.
// An empty href means the image cannot be shipped, so the element is dropped.
func resolveImage(node *xhtml.Node, options Options) (href, alt string) {
	raw := attribute(node, "data-src")
	if raw == "" {
		raw = attribute(node, "src")
	}
	if raw == "" || strings.HasPrefix(raw, "data:") {
		return "", ""
	}
	href = raw
	if options.ResolveImage != nil {
		href = options.ResolveImage(raw)
	}
	if href == "" {
		return "", ""
	}
	if options.OnImage != nil {
		options.OnImage(raw)
	}
	alt = attribute(node, "alt")
	if alt == "" {
		alt = "иллюстрация"
	}
	return href, alt
}

// hasBlockChild reports whether the element already contains block level markup.
func hasBlockChild(node *xhtml.Node) bool {
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == xhtml.ElementNode && blockTags[strings.ToLower(child.Data)] {
			return true
		}
	}
	return false
}

func writeAttributes(out *strings.Builder, tag string, node *xhtml.Node, options Options) {
	switch tag {
	case "a":
		href := attribute(node, "href")
		if href == "" || strings.HasPrefix(href, "#") {
			return
		}
		if !strings.HasPrefix(href, "http://") && !strings.HasPrefix(href, "https://") {
			return
		}
		out.WriteString(` href="` + html.EscapeString(href) + `"`)
	}
}

func attribute(node *xhtml.Node, name string) string {
	for _, attr := range node.Attr {
		if strings.EqualFold(attr.Key, name) {
			return strings.TrimSpace(attr.Val)
		}
	}
	return ""
}

// collapse turns runs of whitespace that HTML ignores into a single space, keeping line breaks out
// of the markup: the layout belongs to the stylesheet. A space at either end survives, because it
// separates this text from an inline element next to it ("<em>Стоп</em> —" must not lose the gap).
func collapse(value string) string {
	words := strings.Fields(value)
	if len(words) == 0 {
		if strings.TrimSpace(value) == "" && value != "" {
			return " "
		}
		return ""
	}
	text := strings.Join(words, " ")
	runes := []rune(value)
	if unicode.IsSpace(runes[0]) {
		text = " " + text
	}
	if unicode.IsSpace(runes[len(runes)-1]) {
		text += " "
	}
	return text
}

// stripTags is the fallback and also used for summaries.
func stripTags(value string) string {
	var out strings.Builder
	depth := 0
	for _, r := range value {
		switch r {
		case '<':
			depth++
		case '>':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				out.WriteRune(r)
			}
		}
	}
	return html.UnescapeString(out.String())
}

// Text turns an HTML fragment into plain text, used for summaries and descriptions. Blocks are
// separated by a blank line so a two-paragraph description keeps its two paragraphs.
func Text(fragment string) string {
	nodes, err := xhtml.ParseFragment(strings.NewReader(fragment), &xhtml.Node{
		Type:     xhtml.ElementNode,
		Data:     "div",
		DataAtom: atom.Div,
	})
	if err != nil {
		return strings.TrimSpace(stripTags(fragment))
	}

	var blocks []string
	var line strings.Builder
	flush := func() {
		if text := strings.TrimSpace(line.String()); text != "" {
			blocks = append(blocks, text)
		}
		line.Reset()
	}

	var walk func(*xhtml.Node)
	walk = func(node *xhtml.Node) {
		switch node.Type {
		case xhtml.TextNode:
			if text := collapse(node.Data); text != "" {
				if line.Len() > 0 {
					line.WriteByte(' ')
				}
				line.WriteString(text)
			}
			return
		case xhtml.ElementNode:
		default:
			return
		}
		if blockTags[strings.ToLower(node.Data)] {
			flush()
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				walk(child)
			}
			flush()
			return
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	for _, node := range nodes {
		walk(node)
	}
	flush()
	return strings.Join(blocks, "\n\n")
}

// InnerHTML returns the raw inner markup of the first element whose class contains want. It is
// how a chapter body is cut out of a full page before FromHTML sanitises it.
func InnerHTML(document, want string) string {
	root, err := xhtml.Parse(strings.NewReader(document))
	if err != nil {
		return ""
	}

	var found *xhtml.Node
	var walk func(*xhtml.Node)
	walk = func(node *xhtml.Node) {
		if found != nil {
			return
		}
		if node.Type == xhtml.ElementNode && hasClass(node, want) {
			found = node
			return
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	if found == nil {
		return ""
	}

	var out strings.Builder
	for child := found.FirstChild; child != nil; child = child.NextSibling {
		_ = xhtml.Render(&out, child)
	}
	return out.String()
}

func hasClass(node *xhtml.Node, want string) bool {
	for _, attr := range node.Attr {
		if attr.Key != "class" {
			continue
		}
		for _, part := range strings.Fields(attr.Val) {
			if part == want {
				return true
			}
		}
	}
	return false
}

// Title returns the text of the first <title> element, or the og:title meta value.
func Title(document string) string {
	root, err := xhtml.Parse(strings.NewReader(document))
	if err != nil {
		return ""
	}

	var title, og string
	var walk func(*xhtml.Node)
	walk = func(node *xhtml.Node) {
		if node.Type == xhtml.ElementNode {
			switch node.Data {
			case "title":
				if title == "" && node.FirstChild != nil {
					title = strings.TrimSpace(node.FirstChild.Data)
				}
			case "meta":
				if og == "" && attribute(node, "property") == "og:title" {
					og = attribute(node, "content")
				}
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	if title != "" {
		return title
	}
	return og
}
