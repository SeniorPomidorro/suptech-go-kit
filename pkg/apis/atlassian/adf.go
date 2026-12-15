package atlassian

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ADF node types.
const (
	adfTypeDoc         = "doc"
	adfTypeParagraph   = "paragraph"
	adfTypeText        = "text"
	adfTypeCodeBlock   = "codeBlock"
	adfTypeHeading     = "heading"
	adfTypeBulletList  = "bulletList"
	adfTypeOrderedList = "orderedList"
	adfTypeListItem    = "listItem"
	adfTypeHardBreak   = "hardBreak"
	adfTypeMention     = "mention"
)

// ADF mark types.
const (
	adfMarkStrong    = "strong"
	adfMarkEm        = "em"
	adfMarkUnderline = "underline"
	adfMarkCode      = "code"
)

type adfMark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

type adfNode struct {
	Type    string         `json:"type"`
	Version int            `json:"version,omitempty"`
	Text    string         `json:"text,omitempty"`
	Marks   []adfMark      `json:"marks,omitempty"`
	Content []adfNode      `json:"content,omitempty"`
	Attrs   map[string]any `json:"attrs,omitempty"`
}

// Inline marker definitions: delimiter → ADF mark type.
// Order matters: longer delimiters are not needed here since all are single-char,
// but we process them by scanning left-to-right with a stack.
var inlineMarkers = []struct {
	delim    byte
	markType string
}{
	{'*', adfMarkStrong},
	{'_', adfMarkEm},
	{'+', adfMarkUnderline},
	{'`', adfMarkCode},
}

// TextToADF converts text with inline formatting into Atlassian Document Format.
//
// Supported markup:
//
//	*bold*        → strong
//	_italic_      → em
//	+underline+   → underline
//	`code`        → code
//	```           → codeBlock (multi-line)
//
// Nesting is supported: *bold _and italic_* produces text with both marks.
func TextToADF(text string) json.RawMessage {
	return marshalADFDoc(splitCodeBlocks(text, true))
}

// PlainTextToADF converts plain text into Atlassian Document Format without inline
// markdown parsing, while still converting ``` fenced blocks into codeBlock nodes.
func PlainTextToADF(text string) json.RawMessage {
	return marshalADFDoc(splitCodeBlocks(text, false))
}

// MentionParagraphADF builds an ADF document whose first paragraph starts with a Jira
// user mention followed by plain text (no inline markup or fenced code blocks).
// Subsequent lines in text become separate plain paragraphs. If accountID is empty,
// it degrades to plain text paragraphs without emitting an invalid mention node.
func MentionParagraphADF(accountID, displayName, text string) json.RawMessage {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	id := strings.TrimSpace(accountID)
	name := strings.TrimPrefix(strings.TrimSpace(displayName), "@")

	if id == "" {
		plain := text
		if name != "" {
			plain = "@" + name + text
		}
		return marshalADFDoc(textToParagraphs(plain, false))
	}

	mentionText := "@"
	if name != "" {
		mentionText = "@" + name
	}

	firstContent := []adfNode{{
		Type: adfTypeMention,
		Attrs: map[string]any{
			"id":   id,
			"text": mentionText,
		},
	}}

	firstLine, rest, hasRest := strings.Cut(text, "\n")
	if firstLine != "" {
		firstContent = append(firstContent, adfNode{Type: adfTypeText, Text: firstLine})
	}
	blocks := []adfNode{{Type: adfTypeParagraph, Content: firstContent}}
	if hasRest {
		blocks = append(blocks, textToParagraphs(rest, false)...)
	}
	return marshalADFDoc(blocks)
}

func marshalADFDoc(blocks []adfNode) json.RawMessage {
	doc := adfNode{
		Type:    adfTypeDoc,
		Version: 1,
		Content: blocks,
	}

	data, _ := json.Marshal(doc)
	return data
}

// splitCodeBlocks splits text into paragraphs and code blocks (``` delimited).
// Fences are only recognised at the beginning of a line (or the beginning of the string).
func splitCodeBlocks(text string, inline bool) []adfNode {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var nodes []adfNode
	const fence = "```"

	for {
		start := indexFence(text, fence)
		if start == -1 {
			// Produce paragraphs when there is remaining text, or when no nodes
			// have been emitted yet (preserves empty-string → single empty paragraph).
			if text != "" || len(nodes) == 0 {
				nodes = append(nodes, textToParagraphs(text, inline)...)
			}
			break
		}

		// Everything before the fence → paragraphs.
		before := text[:start]
		if before != "" {
			before = strings.TrimSuffix(before, "\n")
			nodes = append(nodes, textToParagraphs(before, inline)...)
		}

		rest := text[start+len(fence):]
		// Skip optional language tag on the same line as opening fence.
		if nl := strings.IndexByte(rest, '\n'); nl != -1 {
			rest = rest[nl+1:]
		} else {
			// No newline after the opening fence (e.g. "```go" at EOF) —
			// the entire opening line is a language tag with no code body.
			rest = ""
		}

		end := indexFence(rest, fence)
		if end == -1 {
			// No closing fence — treat the rest as a code block.
			code := strings.TrimRight(rest, "\n")
			nodes = append(nodes, makeCodeBlock(code))
			break
		}

		code := rest[:end]
		code = strings.TrimRight(code, "\n")
		nodes = append(nodes, makeCodeBlock(code))

		// Continue after the closing fence, consuming trailing horizontal spaces on the fence line.
		after := rest[end+len(fence):]
		if nl := strings.IndexByte(after, '\n'); nl != -1 {
			if strings.Trim(after[:nl], " \t") == "" {
				after = after[nl+1:]
			}
		} else if strings.Trim(after, " \t") == "" {
			after = ""
		}
		text = after
	}
	return nodes
}

// indexFence returns the index of the first occurrence of fence that appears at
// the start of a line (i.e. at position 0 or right after '\n'). Returns -1 if
// no line-start fence is found.
func indexFence(s, fence string) int {
	off := 0
	for {
		i := strings.Index(s[off:], fence)
		if i == -1 {
			return -1
		}
		abs := off + i
		if abs == 0 || s[abs-1] == '\n' {
			return abs
		}
		off = abs + 1
	}
}

func makeCodeBlock(code string) adfNode {
	if code == "" {
		return adfNode{Type: adfTypeCodeBlock}
	}
	return adfNode{
		Type:    adfTypeCodeBlock,
		Content: []adfNode{{Type: adfTypeText, Text: code}},
	}
}

// textToParagraphs splits plain text lines into paragraph nodes, optionally parsing inline formatting.
func textToParagraphs(text string, inline bool) []adfNode {
	lines := strings.Split(text, "\n")
	paragraphs := make([]adfNode, 0, len(lines))

	for _, line := range lines {
		p := adfNode{Type: adfTypeParagraph}
		if line != "" {
			if inline {
				p.Content = parseInline(line)
			} else {
				p.Content = []adfNode{{Type: adfTypeText, Text: line}}
			}
		}
		paragraphs = append(paragraphs, p)
	}
	return paragraphs
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// parseInline parses a single line for inline formatting markers with nesting support.
// It uses a stack-based approach: when a delimiter is found, we push it;
// when the same delimiter is found again, we pop and wrap the content with the mark.
func parseInline(text string) []adfNode {
	type stackEntry struct {
		delim    byte
		markType string
		pos      int // position in the result slice where this group starts
	}

	var (
		result []adfNode
		stack  []stackEntry
		buf    strings.Builder
	)

	flushBuf := func() {
		if buf.Len() > 0 {
			result = append(result, adfNode{Type: adfTypeText, Text: buf.String()})
			buf.Reset()
		}
	}

	i := 0
	for i < len(text) {
		ch := text[i]

		// Check if this character is an inline delimiter.
		var marker *struct {
			delim    byte
			markType string
		}
		for idx := range inlineMarkers {
			if inlineMarkers[idx].delim == ch {
				marker = &inlineMarkers[idx]
				break
			}
		}

		if marker == nil {
			buf.WriteByte(ch)
			i++
			continue
		}

		// For backtick inline code: no nesting, find closing backtick directly.
		if ch == '`' {
			end := strings.IndexByte(text[i+1:], '`')
			if end == -1 {
				buf.WriteByte(ch)
				i++
				continue
			}
			if end == 0 {
				// Empty backtick span (``) must stay literal; Jira ADF forbids empty text nodes.
				buf.WriteString("``")
				i += 2
				continue
			}
			flushBuf()
			result = append(result, adfNode{
				Type:  adfTypeText,
				Text:  text[i+1 : i+1+end],
				Marks: []adfMark{{Type: adfMarkCode}},
			})
			i = i + 1 + end + 1
			continue
		}

		// Skip contiguous runs of identical delimiters adjacent to word runes
		// (e.g. foo__bar, __init__, C++).
		runEnd := i + 1
		for runEnd < len(text) && text[runEnd] == ch {
			runEnd++
		}
		if runEnd-i > 1 {
			if wordBefore(text, i) || wordAt(text, runEnd) {
				buf.WriteString(text[i:runEnd])
				i = runEnd
				continue
			}
		}

		// Check if we already have this delimiter on the stack (closing).
		found := -1
		for si := len(stack) - 1; si >= 0; si-- {
			if stack[si].delim == ch {
				found = si
				break
			}
		}

		prevWord := wordBefore(text, i)
		nextWord := wordAt(text, i+1)

		if found >= 0 {
			if nextWord || spaceBefore(text, i) {
				if !prevWord && !spaceAt(text, i+1) {
					// Stale unclosed opener (e.g. "_private_var and _italic_") becomes
					// literal text so a new word-boundary opener can start cleanly.
					flushBuf()
					entry := stack[found]
					result = insertLiteralText(result, entry.pos, string(entry.delim))
					stack = append(stack[:found], stack[found+1:]...)
					for si := found; si < len(stack); si++ {
						stack[si].pos++
					}
					stack = append(stack, stackEntry{
						delim:    ch,
						markType: marker.markType,
						pos:      len(result),
					})
					i++
					continue
				}
				// Intra-word or space-preceded delimiters (e.g. a_b_c, 2 * 3) must not close formatting.
				buf.WriteByte(ch)
				i++
				continue
			}
			// Closing: flush buffer, re-insert any unclosed inner delimiters as literals,
			// then wrap everything from stack entry's pos onward.
			flushBuf()
			entry := stack[found]
			for si := len(stack) - 1; si > found; si-- {
				result = insertLiteralText(result, stack[si].pos, string(stack[si].delim))
			}
			stack = stack[:found]

			// Collect the nodes that belong to this marked group.
			group := make([]adfNode, len(result)-entry.pos)
			copy(group, result[entry.pos:])
			result = result[:entry.pos]

			// Apply the mark to every text node in the group, except inline code
			// (Jira ADF schema forbids combining code with strong/em/underline).
			for gi := range group {
				if slices.ContainsFunc(group[gi].Marks, func(m adfMark) bool { return m.Type == adfMarkCode }) {
					continue
				}
				group[gi].Marks = append(group[gi].Marks, adfMark{Type: entry.markType})
			}
			result = append(result, group...)
		} else {
			// Intra-word or space-followed delimiters (e.g. slack_channel, 2 * 3) must not open formatting.
			if prevWord || spaceAt(text, i+1) {
				buf.WriteByte(ch)
				i++
				continue
			}
			// Opening: flush buffer and push onto stack.
			flushBuf()
			stack = append(stack, stackEntry{
				delim:    ch,
				markType: marker.markType,
				pos:      len(result),
			})
		}
		i++
	}

	// Flush remaining buffer.
	flushBuf()

	// Any unclosed delimiters on the stack: re-insert delimiter characters as literal text.
	// We process from innermost to outermost to maintain correct positions.
	for si := len(stack) - 1; si >= 0; si-- {
		entry := stack[si]
		result = insertLiteralText(result, entry.pos, string(entry.delim))
	}

	return result
}

func wordBefore(s string, idx int) bool {
	if idx <= 0 {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(s[:idx])
	return isWordRune(r)
}

func wordAt(s string, idx int) bool {
	if idx >= len(s) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[idx:])
	return isWordRune(r)
}

func spaceBefore(s string, idx int) bool {
	if idx <= 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:idx])
	return unicode.IsSpace(r)
}

func spaceAt(s string, idx int) bool {
	if idx >= len(s) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[idx:])
	return unicode.IsSpace(r)
}

func insertLiteralText(nodes []adfNode, pos int, s string) []adfNode {
	delimNode := adfNode{Type: adfTypeText, Text: s}
	expanded := make([]adfNode, 0, len(nodes)+1)
	expanded = append(expanded, nodes[:pos]...)
	expanded = append(expanded, delimNode)
	expanded = append(expanded, nodes[pos:]...)
	return expanded
}

// ADFToText extracts text from an ADF document, restoring inline formatting markers.
//
// Supported marks are converted back:
//
//	strong    → *text*
//	em        → _text_
//	underline → +text+
//	code      → `text`
//
// Code blocks are rendered with ``` fences.
// Lists (bullet/ordered), headings, and hardBreak nodes are also supported.
//
// If the input is a plain JSON string (e.g. from Jira API v2), it is returned as-is.
// Returns empty string if the input is empty or not valid JSON.
func ADFToText(adf json.RawMessage) string {
	if len(adf) == 0 {
		return ""
	}

	// Plain string fallback (Jira API v2 returns text fields as strings).
	var plain string
	if err := json.Unmarshal(adf, &plain); err == nil {
		return plain
	}

	var doc adfNode
	if err := json.Unmarshal(adf, &doc); err != nil {
		return ""
	}

	var b strings.Builder
	renderBlocks(&b, doc.Content, 0)
	return strings.TrimSpace(b.String())
}

func renderBlocks(b *strings.Builder, nodes []adfNode, depth int) {
	for _, node := range nodes {
		switch node.Type {
		case adfTypeCodeBlock:
			b.WriteString("```\n")
			extractPlainText(b, node.Content)
			b.WriteString("\n```\n")
		case adfTypeParagraph, adfTypeHeading:
			renderInlineNodes(b, node.Content)
			b.WriteByte('\n')
		case adfTypeBulletList, adfTypeOrderedList:
			renderBlocks(b, node.Content, depth)
		case adfTypeListItem:
			b.WriteString(strings.Repeat("  ", depth))
			b.WriteString("- ")
			renderBlocks(b, node.Content, depth+1)
		case adfTypeHardBreak:
			b.WriteByte('\n')
		case adfTypeText:
			renderInlineNodes(b, []adfNode{node})
			b.WriteByte('\n')
		default:
			renderBlocks(b, node.Content, depth)
		}
	}
}

var markToDelim = map[string]byte{
	adfMarkStrong:    '*',
	adfMarkEm:        '_',
	adfMarkUnderline: '+',
	adfMarkCode:      '`',
}

func renderInlineNodes(b *strings.Builder, nodes []adfNode) {
	for i, node := range nodes {
		switch {
		case node.Type == adfTypeHardBreak:
			b.WriteByte('\n')
		case node.Type == adfTypeMention:
			if node.Text != "" {
				b.WriteString(node.Text)
			} else if t, ok := node.Attrs["text"].(string); ok {
				b.WriteString(t)
			}
		case node.Type == adfTypeText:
			// Determine which delimiters wrap this text node.
			var delims []byte
			for _, m := range node.Marks {
				if d, ok := markToDelim[m.Type]; ok {
					delims = append(delims, d)
				}
			}
			for _, d := range delims {
				b.WriteByte(d)
			}
			b.WriteString(node.Text)
			// Close in reverse order.
			for j := len(delims) - 1; j >= 0; j-- {
				b.WriteByte(delims[j])
			}
			// the text would lose a hyperlink's target, so keep it once after the linked run
			href := linkHref(node.Marks)
			if href != "" && href != node.Text && (i+1 == len(nodes) || linkHref(nodes[i+1].Marks) != href) {
				b.WriteString(" (" + href + ")")
			}
		default:
			// Unknown inline nodes (emoji, inlineCard, etc.):
			// extract any nested text or fall back to node's own text field.
			if node.Text != "" {
				b.WriteString(node.Text)
			}
			if len(node.Content) > 0 {
				renderInlineNodes(b, node.Content)
			} else if url, ok := node.Attrs["url"].(string); ok && node.Text == "" {
				b.WriteString(url)
			}
		}
	}
}

func linkHref(marks []adfMark) string {
	for _, m := range marks {
		if m.Type == "link" {
			href, _ := m.Attrs["href"].(string)
			return href
		}
	}
	return ""
}

func extractPlainText(b *strings.Builder, nodes []adfNode) {
	for _, node := range nodes {
		if node.Text != "" {
			b.WriteString(node.Text)
		}
		if len(node.Content) > 0 {
			extractPlainText(b, node.Content)
		}
	}
}
