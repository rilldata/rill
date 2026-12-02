package email

import (
	"html"
	"html/template"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// markdownEscapable are the characters that a backslash escapes in the Markdown subset.
const markdownEscapable = "\\*_[]`-"

// RenderMarkdown renders the Markdown subset of notification templates as HTML and as plain text.
// The subset has **bold**, _italics_ (or *italics*), [links](https://example.com) with http, https or mailto URLs,
// paragraphs separated by blank lines, line breaks, and bullet lists with lines that start with "- ".
// Everything else, including HTML, is shown as text.
// A backslash before one of \ * _ [ ] ` - shows that character as is.
// Links are styled with linkColor, which must be a CSS color.
func RenderMarkdown(src, linkColor string) (template.HTML, string) {
	var htmlOut, textOut strings.Builder
	for i, block := range markdownBlocks(src) {
		if i > 0 {
			textOut.WriteString("\n\n")
		}
		if block.list {
			htmlOut.WriteString(`<ul style="margin:0 0 16px 0;padding:0 0 0 24px;">`)
			for j, item := range block.lines {
				nodes := parseMarkdownInline(item)
				htmlOut.WriteString(`<li style="margin:0 0 4px 0;">`)
				writeMarkdownHTML(&htmlOut, nodes, linkColor)
				htmlOut.WriteString("</li>")
				if j > 0 {
					textOut.WriteString("\n")
				}
				textOut.WriteString("- ")
				writeMarkdownText(&textOut, nodes)
			}
			htmlOut.WriteString("</ul>")
			continue
		}
		htmlOut.WriteString(`<p style="margin:0 0 16px 0;">`)
		for j, line := range block.lines {
			if j > 0 {
				htmlOut.WriteString("<br />")
				textOut.WriteString("\n")
			}
			nodes := parseMarkdownInline(line)
			writeMarkdownHTML(&htmlOut, nodes, linkColor)
			writeMarkdownText(&textOut, nodes)
		}
		htmlOut.WriteString("</p>")
	}
	return template.HTML(htmlOut.String()), textOut.String() // #nosec G203 // All text is escaped by writeMarkdownHTML
}

// markdownBlock is a paragraph or a bullet list.
type markdownBlock struct {
	list  bool
	lines []string // Lines of a paragraph, or items of a list
}

// markdownBlocks splits Markdown source into paragraphs and bullet lists.
// Blank lines end a block, and a block switches between paragraph and list where its lines start or stop starting with "- ".
// A list item continues on lines that don't start with "- " and aren't separated from it by a blank line.
func markdownBlocks(src string) []markdownBlock {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	var blocks []markdownBlock
	var cur *markdownBlock
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			cur = nil
			continue
		}
		item, isItem := strings.CutPrefix(trimmed, "- ")
		if !isItem {
			item, isItem = strings.CutPrefix(trimmed, "* ")
		}
		switch {
		case isItem:
			if cur == nil || !cur.list {
				blocks = append(blocks, markdownBlock{list: true})
				cur = &blocks[len(blocks)-1]
			}
			cur.lines = append(cur.lines, strings.TrimSpace(item))
		case cur != nil && cur.list:
			cur.lines[len(cur.lines)-1] += " " + trimmed
		default:
			if cur == nil {
				blocks = append(blocks, markdownBlock{})
				cur = &blocks[len(blocks)-1]
			}
			cur.lines = append(cur.lines, trimmed)
		}
	}
	return blocks
}

// markdownNode is a node of inline Markdown: text, or bold, italic or link with children.
type markdownNode struct {
	kind     markdownNodeKind
	text     string // For text nodes
	url      string // For links
	children []markdownNode
}

type markdownNodeKind int

const (
	markdownText markdownNodeKind = iota
	markdownBold
	markdownItalic
	markdownLink
)

// parseMarkdownInline parses the inline Markdown of one line.
// Delimiters without a match are shown as text.
func parseMarkdownInline(s string) []markdownNode {
	var nodes []markdownNode
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			nodes = append(nodes, markdownNode{kind: markdownText, text: text.String()})
			text.Reset()
		}
	}

	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && strings.IndexByte(markdownEscapable, s[i+1]) >= 0:
			text.WriteByte(s[i+1])
			i += 2
			continue
		case strings.HasPrefix(s[i:], "**"):
			if end := findMarkdownDelimiter(s, i+2, "**"); end > i+2 {
				flush()
				nodes = append(nodes, markdownNode{kind: markdownBold, children: parseMarkdownInline(s[i+2 : end])})
				i = end + 2
				continue
			}
			text.WriteString("**")
			i += 2
			continue
		case (c == '_' || c == '*') && canOpenEmphasis(s, i):
			if end := findEmphasisClose(s, i+1, c); end > 0 {
				flush()
				nodes = append(nodes, markdownNode{kind: markdownItalic, children: parseMarkdownInline(s[i+1 : end])})
				i = end + 1
				continue
			}
		case c == '[':
			if node, n, ok := parseMarkdownLink(s[i:]); ok {
				flush()
				nodes = append(nodes, node)
				i += n
				continue
			}
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		text.WriteString(s[i : i+size])
		i += size
	}
	flush()
	return nodes
}

// parseMarkdownLink parses a link at the start of s.
// It returns the link node and its length, or false if s doesn't start with a link to an allowed URL.
func parseMarkdownLink(s string) (markdownNode, int, bool) {
	closeText := findMarkdownDelimiter(s, 1, "]")
	if closeText < 0 || !strings.HasPrefix(s[closeText:], "](") {
		return markdownNode{}, 0, false
	}
	closeURL := strings.IndexByte(s[closeText+2:], ')')
	if closeURL < 0 {
		return markdownNode{}, 0, false
	}
	closeURL += closeText + 2
	link := strings.TrimSpace(s[closeText+2 : closeURL])
	if !isMarkdownLinkURL(link) {
		return markdownNode{}, 0, false
	}
	return markdownNode{kind: markdownLink, url: link, children: parseMarkdownInline(s[1:closeText])}, closeURL + 1, true
}

// isMarkdownLinkURL reports whether a link URL uses an allowed scheme.
func isMarkdownLinkURL(link string) bool {
	if strings.ContainsAny(link, " \t\n") {
		return false
	}
	u, err := url.Parse(link)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	case "mailto":
		return u.Opaque != ""
	default:
		return false
	}
}

// findMarkdownDelimiter returns the index of the first unescaped delim in s at or after start, or -1.
func findMarkdownDelimiter(s string, start int, delim string) int {
	for i := start; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if strings.HasPrefix(s[i:], delim) {
			return i
		}
	}
	return -1
}

// canOpenEmphasis reports whether the _ or * at i can start italics: it's followed by a non-space,
// and an underscore isn't inside a word (as in snake_case).
func canOpenEmphasis(s string, i int) bool {
	if i+1 >= len(s) || s[i+1] == ' ' || s[i+1] == s[i] {
		return false
	}
	if s[i] == '_' && i > 0 {
		r, _ := utf8.DecodeLastRuneInString(s[:i])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// findEmphasisClose returns the index of the _ or * that closes italics opened before start, or -1.
// The closing delimiter follows a non-space, and an underscore isn't followed by a letter or digit.
func findEmphasisClose(s string, start int, delim byte) int {
	for i := start; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] != delim || s[i-1] == ' ' {
			continue
		}
		if delim == '*' && i+1 < len(s) && s[i+1] == '*' {
			i++ // Skip bold delimiters inside italics
			continue
		}
		if delim == '_' && i+1 < len(s) {
			r, _ := utf8.DecodeRuneInString(s[i+1:])
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				continue
			}
		}
		return i
	}
	return -1
}

func writeMarkdownHTML(b *strings.Builder, nodes []markdownNode, linkColor string) {
	for _, n := range nodes {
		switch n.kind {
		case markdownText:
			b.WriteString(html.EscapeString(n.text))
		case markdownBold:
			b.WriteString("<strong>")
			writeMarkdownHTML(b, n.children, linkColor)
			b.WriteString("</strong>")
		case markdownItalic:
			b.WriteString("<em>")
			writeMarkdownHTML(b, n.children, linkColor)
			b.WriteString("</em>")
		case markdownLink:
			b.WriteString(`<a href="`)
			b.WriteString(html.EscapeString(n.url))
			b.WriteString(`" style="color:`)
			b.WriteString(html.EscapeString(linkColor))
			b.WriteString(`;text-decoration:underline;">`)
			writeMarkdownHTML(b, n.children, linkColor)
			b.WriteString("</a>")
		}
	}
}

func writeMarkdownText(b *strings.Builder, nodes []markdownNode) {
	for _, n := range nodes {
		switch n.kind {
		case markdownText:
			b.WriteString(n.text)
		case markdownBold, markdownItalic:
			writeMarkdownText(b, n.children)
		case markdownLink:
			var label strings.Builder
			writeMarkdownText(&label, n.children)
			b.WriteString(label.String())
			if target := strings.TrimPrefix(n.url, "mailto:"); label.String() != n.url && label.String() != target {
				b.WriteString(" (" + target + ")")
			}
		}
	}
}
