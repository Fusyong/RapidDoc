// Markdown 生成对齐 ah21 的两处增强：每页前的 <!-- page N -->，
// 以及从废弃块里抽出的 Markdown 脚注。正文结构沿用当前引擎的块类型。
package ah21

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode"
)

// 行首注释码：1–2 个字母、数字或带圈数字，后面必须有空白。
// 同一行空白后的文字算这条脚注的正文。
var footnoteMarker = regexp.MustCompile(`^([a-zA-Z0-9①②③④⑤⑥⑦⑧⑨⑩]{1,2})\s+([\s\S]*)$`)

type middleFile struct {
	PdfInfo []pdfPage `json:"pdf_info"`
}

type pdfPage struct {
	PageIdx         int     `json:"page_idx"`
	ParaBlocks      []block `json:"para_blocks"`
	DiscardedBlocks []block `json:"discarded_blocks"`
}

type block struct {
	Type          string  `json:"type"`
	Level         *int    `json:"level"`
	Lines         []line  `json:"lines"`
	Blocks        []block `json:"blocks"`
	OriginalLabel string  `json:"original_label"`
}

type line struct {
	Spans           []span `json:"spans"`
	IsListStartLine bool   `json:"is_list_start_line"`
}

type span struct {
	Type          string          `json:"type"`
	Content       json.RawMessage `json:"content"`
	HTML          string          `json:"html"`
	ImagePath     string          `json:"image_path"`
	OriginalLabel string          `json:"original_label"`
	TextFallback  bool            `json:"text_fallback"`
	BBox          []float64       `json:"bbox"`
}

// MarkdownFromMiddle 把 middle JSON 写成带页码标记和脚注的 Markdown。
// imagePrefix 是图片相对目录，通常为 "images"。
func MarkdownFromMiddle(middleJSON []byte, imagePrefix string, includeFootnotes, includePageNumbers bool) (string, error) {
	var doc middleFile
	if err := json.Unmarshal(middleJSON, &doc); err != nil {
		return "", err
	}
	if imagePrefix == "" {
		imagePrefix = "images"
	}
	var parts []string
	for _, page := range doc.PdfInfo {
		if len(page.ParaBlocks) == 0 {
			continue
		}
		if includePageNumbers {
			parts = append(parts, fmt.Sprintf("<!-- page %d -->", page.PageIdx+1))
		}
		for _, b := range page.ParaBlocks {
			text := blockMarkdown(b, imagePrefix)
			if text != "" {
				parts = append(parts, text)
			}
		}
		if includeFootnotes {
			var notes []string
			for _, discarded := range page.DiscardedBlocks {
				if !isFootnoteBlock(discarded) {
					continue
				}
				notes = append(notes, formatFootnotes(discarded)...)
			}
			if len(notes) > 0 {
				parts = append(parts, "")
				parts = append(parts, "<!-- footnote -->")
				parts = append(parts, notes...)
			}
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

func blockMarkdown(b block, prefix string) string {
	switch b.Type {
	case "text", "list", "index":
		return mergeBlock(b)
	case "title":
		n := 1
		if b.Level != nil {
			n = *b.Level
		}
		if n > 4 {
			n = 4
		}
		if n < 0 {
			n = 0
		}
		heading := strings.Repeat("#", n)
		text := mergeBlock(b)
		text = strings.ReplaceAll(text, "-\n", "")
		text = strings.ReplaceAll(text, "\n", " ")
		if heading == "" {
			return strings.TrimSpace(text)
		}
		return strings.TrimSpace(heading + " " + text)
	case "interline_equation":
		if len(b.Lines) == 0 || len(b.Lines[0].Spans) == 0 {
			return ""
		}
		s := b.Lines[0].Spans[0]
		if strings.TrimSpace(spanText(s)) != "" {
			return mergeBlock(b)
		}
		if s.ImagePath != "" {
			return fmt.Sprintf("![](%s/%s)", prefix, s.ImagePath)
		}
		return ""
	case "image":
		return imageMarkdown(b, prefix)
	case "table":
		return tableMarkdown(b, prefix)
	default:
		return ""
	}
}

func imageMarkdown(b block, prefix string) string {
	var text strings.Builder
	footnote := false
	for _, child := range b.Blocks {
		if child.Type == "image_footnote" {
			footnote = true
			break
		}
	}
	if footnote {
		for _, child := range b.Blocks {
			if child.Type != "image_caption" {
				continue
			}
			text.WriteString(mergeBlock(child))
			text.WriteString("  \n")
		}
	}
	for _, child := range b.Blocks {
		if child.Type != "image_body" {
			continue
		}
		for _, s := range allSpans(child) {
			if s.Type == "image" && s.ImagePath != "" {
				text.WriteString(fmt.Sprintf("![](%s/%s)", prefix, s.ImagePath))
			}
			if !footnote && s.OriginalLabel == "seal" {
				seal := strings.TrimSpace(spanText(s))
				if seal != "" {
					text.WriteString("  \n")
					text.WriteString(seal)
				}
			}
		}
	}
	captionType := "image_caption"
	if footnote {
		captionType = "image_footnote"
	}
	for _, child := range b.Blocks {
		if child.Type != captionType {
			continue
		}
		text.WriteString("  \n")
		text.WriteString(mergeBlock(child))
	}
	return strings.TrimSpace(text.String())
}

func tableMarkdown(b block, prefix string) string {
	var text strings.Builder
	for _, child := range b.Blocks {
		if child.Type != "table_caption" {
			continue
		}
		text.WriteString(mergeBlock(child))
		text.WriteString("  \n")
	}
	for _, child := range b.Blocks {
		if child.Type != "table_body" {
			continue
		}
		for _, s := range allSpans(child) {
			if s.Type != "table" {
				continue
			}
			if strings.TrimSpace(s.HTML) != "" {
				if s.TextFallback {
					text.WriteString(html.UnescapeString(stripTags(s.HTML)))
					text.WriteByte('\n')
				} else {
					text.WriteByte('\n')
					text.WriteString(s.HTML)
					text.WriteByte('\n')
				}
			} else if s.ImagePath != "" {
				text.WriteString(fmt.Sprintf("![](%s/%s)", prefix, s.ImagePath))
			}
		}
	}
	for _, child := range b.Blocks {
		if child.Type != "table_footnote" {
			continue
		}
		text.WriteByte('\n')
		text.WriteString(mergeBlock(child))
		text.WriteString("  ")
	}
	return strings.TrimSpace(text.String())
}

func allSpans(b block) []span {
	var out []span
	for _, line := range b.Lines {
		out = append(out, line.Spans...)
	}
	return out
}

func mergeBlock(b block) string {
	if isAlgorithm(b) {
		var lines []string
		for _, line := range b.Lines {
			var text strings.Builder
			for _, s := range line.Spans {
				switch s.Type {
				case "text":
					text.WriteString(fullToHalf(spanText(s)))
				case "inline_equation", "interline_equation", "checkbox":
					text.WriteString(spanText(s))
				}
			}
			lines = append(lines, strings.TrimRightFunc(text.String(), unicode.IsSpace))
		}
		code := strings.Trim(strings.Join(lines, "\n"), "\n")
		if code == "" {
			return ""
		}
		return "```txt\n" + code + "\n```"
	}

	var rendered strings.Builder
	var previousTailText bool
	for _, line := range b.Lines {
		lineText, firstText, lastText := mergeLine(line)
		if lineText == "" {
			continue
		}
		if rendered.Len() > 0 {
			switch {
			case line.IsListStartLine:
				rendered.WriteString("  \n")
			case previousTailText && firstText && joinWithoutSpace(rendered.String(), lineText):
				// 中文行之间不补空格；西文行末连字符则删掉再接上。
			default:
				rendered.WriteByte(' ')
			}
		}
		rendered.WriteString(lineText)
		previousTailText = lastText
	}
	return strings.TrimSpace(rendered.String())
}

func mergeLine(line line) (text string, firstText, lastText bool) {
	var rendered strings.Builder
	var previous *span
	var previousValue string
	seen := false
	for i := range line.Spans {
		s := line.Spans[i]
		value := spanText(s)
		var out string
		switch s.Type {
		case "text":
			value = fullToHalf(value)
			out = strings.TrimSpace(escapeMarkdown(value))
		case "inline_equation":
			if strings.TrimSpace(value) == "" {
				continue
			}
			out = "$" + value + "$"
		case "interline_equation":
			if strings.TrimSpace(value) == "" {
				continue
			}
			out = "\n$$\n" + value + "\n$$\n"
		case "checkbox":
			out = strings.TrimSpace(value)
		default:
			continue
		}
		if out == "" {
			continue
		}
		if previous != nil {
			rendered.WriteString(spanSeparator(*previous, previousValue, s, value))
		} else {
			firstText = s.Type == "text"
		}
		rendered.WriteString(out)
		previous = &line.Spans[i]
		previousValue = value
		lastText = s.Type == "text"
		seen = true
	}
	if !seen {
		return "", false, false
	}
	return rendered.String(), firstText, lastText
}

func spanSeparator(prev span, prevValue string, next span, nextValue string) string {
	if prev.Type != "text" || next.Type != "text" {
		return " "
	}
	if strings.HasSuffix(prevValue, " ") || strings.HasSuffix(prevValue, "\t") || strings.HasPrefix(nextValue, " ") || strings.HasPrefix(nextValue, "\t") {
		return " "
	}
	if len(prev.BBox) >= 4 && len(next.BBox) >= 4 {
		h := prev.BBox[3] - prev.BBox[1]
		if nextH := next.BBox[3] - next.BBox[1]; nextH < h {
			h = nextH
		}
		if h > 0 && next.BBox[0]-prev.BBox[2] > 0.15*h {
			return " "
		}
		if h > 0 {
			return ""
		}
	}
	if endsWithCJK(prevValue) && startsWithCJK(nextValue) {
		return ""
	}
	return " "
}

func joinWithoutSpace(already, next string) bool {
	already = strings.TrimRightFunc(already, unicode.IsSpace)
	if already == "" || next == "" {
		return false
	}
	last := lastRune(already)
	if last == '-' || last == '\u00ad' || last == '\u2010' || last == '\u2011' || last == '\u2043' {
		return false
	}
	return endsWithCJK(already) && startsWithCJK(next)
}

func isAlgorithm(b block) bool {
	if b.OriginalLabel == "algorithm" {
		return true
	}
	for _, line := range b.Lines {
		for _, s := range line.Spans {
			if s.OriginalLabel == "algorithm" {
				return true
			}
		}
	}
	return false
}

func isFootnoteBlock(b block) bool {
	if b.Type != "discarded" {
		return false
	}
	for _, line := range b.Lines {
		for _, s := range line.Spans {
			if s.OriginalLabel == "footnote" {
				return true
			}
		}
	}
	return false
}

func formatFootnotes(b block) []string {
	var notes []string
	var marker string
	var content []string
	flush := func() {
		if marker == "" {
			return
		}
		text := strings.TrimSpace(strings.Join(content, " "))
		if text != "" {
			notes = append(notes, fmt.Sprintf("[^%s]: %s", marker, text))
		}
	}
	for _, line := range b.Lines {
		lineText := footnoteLineText(line)
		if lineText == "" {
			continue
		}
		if m := footnoteMarker.FindStringSubmatch(lineText); m != nil {
			flush()
			marker = m[1]
			rest := strings.TrimSpace(m[2])
			if rest == "" {
				content = nil
			} else {
				content = []string{rest}
			}
			continue
		}
		if marker != "" {
			content = append(content, lineText)
		}
	}
	flush()
	return notes
}

func footnoteLineText(line line) string {
	var text strings.Builder
	for _, s := range line.Spans {
		if s.Type == "text" {
			text.WriteString(fullToHalf(spanText(s)))
		}
	}
	return strings.TrimSpace(text.String())
}

func spanText(s span) string {
	if len(s.Content) == 0 || string(s.Content) == "null" {
		return ""
	}
	var asString string
	if err := json.Unmarshal(s.Content, &asString); err == nil {
		return asString
	}
	var parts []string
	if err := json.Unmarshal(s.Content, &parts); err == nil {
		var kept []string
		for _, part := range parts {
			if strings.TrimSpace(part) != "" {
				kept = append(kept, part)
			}
		}
		return strings.Join(kept, " ")
	}
	return strings.Trim(string(s.Content), `"`)
}

func escapeMarkdown(content string) string {
	for _, char := range []string{"*", "`", "~"} {
		content = strings.ReplaceAll(content, char, "\\"+char)
	}
	return content
}

func fullToHalf(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\u3000':
			b.WriteRune(' ')
		case r >= '\uFF01' && r <= '\uFF5E':
			b.WriteRune(r - 0xFEE0)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func startsWithCJK(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		return isCJK(r)
	}
	return false
}

func endsWithCJK(s string) bool {
	var last rune
	any := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		last = r
		any = true
	}
	return any && isCJK(last)
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r)
}

func lastRune(s string) rune {
	var last rune
	for _, r := range s {
		last = r
	}
	return last
}
