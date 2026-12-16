package ah21

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/font"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

const verticalRatio = 2.0

var (
	trTag = regexp.MustCompile(`(?i)<tr\b`)
	tagRe = regexp.MustCompile(`(?i)<br\s*/?>|<[^>]+>`)

	fontMu   sync.Mutex
	fontName string
)

type layerPage struct {
	PreprocBlocks []block   `json:"preproc_blocks"`
	ParaBlocks    []block   `json:"para_blocks"`
	PageSize      []float64 `json:"page_size"`
}

type layerDoc struct {
	PdfInfo []layerPage `json:"pdf_info"`
}

type textStamp struct {
	page int
	text string
	x, y float64
	size float64
}

// CreateLayeredPDF 在原 PDF 上叠一层几乎透明、仍可检索的文字。
// 坐标按页面宽高，把自上而下的 bbox 换成自下而上的位置。
func CreateLayeredPDF(pdfBytes, middleJSON []byte, outputPath, fontPath string, ignore []string) error {
	prepared, err := normalizePageRotation(pdfBytes)
	if err != nil {
		return err
	}
	var doc layerDoc
	if err = json.Unmarshal(middleJSON, &doc); err != nil {
		return err
	}
	name, err := prepareCJKFont(fontPath)
	if err != nil {
		return err
	}
	conf := model.NewDefaultConfiguration()
	dims, err := api.PageDims(bytes.NewReader(prepared), conf)
	pages := make([]pageBox, len(dims))
	if err == nil {
		for i, dim := range dims {
			pages[i] = pageBox{width: dim.Width, height: dim.Height}
		}
	}
	if len(pages) == 0 {
		pages, err = readPageBoxes(prepared)
	}
	if err != nil || len(pages) == 0 {
		pages = boxesFromMiddle(doc)
	}
	if len(pages) == 0 {
		return fmt.Errorf("PDF 没有页面")
	}

	ignoreSet := map[string]bool{}
	for _, item := range ignore {
		ignoreSet[item] = true
	}
	var stamps []textStamp
	limit := len(pages)
	if len(doc.PdfInfo) < limit {
		limit = len(doc.PdfInfo)
	}
	for i := 0; i < limit; i++ {
		blocks := doc.PdfInfo[i].PreprocBlocks
		if len(blocks) == 0 {
			blocks = doc.PdfInfo[i].ParaBlocks
		}
		for _, b := range blocks {
			collectBlock(&stamps, i+1, b, pages[i], ignoreSet)
		}
	}

	byPage := map[int][]*model.Watermark{}
	for _, stamp := range stamps {
		points := int(stamp.size + 0.5)
		if points < 1 {
			points = 1
		}
		desc := fmt.Sprintf(
			"position:bl, offset:%.2f %.2f, fontname:%s, scriptname:HANS, points:%d, opacity:0.01, scalefactor:1 abs, fillcolor:#000000",
			stamp.x, stamp.y, name, points,
		)
		wm, err := pdfcpu.ParseTextWatermarkDetails(stamp.text, desc, true, types.POINTS)
		if err != nil {
			return err
		}
		byPage[stamp.page] = append(byPage[stamp.page], wm)
	}
	var out bytes.Buffer
	if len(byPage) == 0 {
		out.Write(prepared)
	} else if err = api.AddWatermarksSliceMap(bytes.NewReader(prepared), &out, byPage, conf); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(outputPath, out.Bytes(), 0o644)
}

func collectBlock(stamps *[]textStamp, page int, b block, box pageBox, ignore map[string]bool) {
	switch b.Type {
	case "text", "title", "interline_equation", "list", "index":
		collectSpans(stamps, page, b, b.Type, box, ignore)
	case "image", "table":
		for _, child := range b.Blocks {
			collectSpans(stamps, page, child, child.Type, box, ignore)
		}
	}
}

func collectSpans(stamps *[]textStamp, page int, b block, blockType string, box pageBox, ignore map[string]bool) {
	if ignore[blockType] {
		return
	}
	for _, line := range b.Lines {
		for _, s := range line.Spans {
			text := ""
			switch s.Type {
			case "text":
				text = strings.TrimSpace(spanText(s))
			case "table":
				text = tablePlain(s)
			default:
				continue
			}
			text = strings.ReplaceAll(text, "\n", " ")
			if text == "" || len(s.BBox) < 4 {
				continue
			}
			x0, yTop, w, h := canvasRect(box, s.BBox)
			if w <= 0 || h <= 0 {
				continue
			}
			label := s.OriginalLabel
			if label == "" {
				label = b.OriginalLabel
			}
			if s.Type != "table" && (label == "vertical_text" || h/w > verticalRatio) {
				chars := []rune(text)
				leading := h / float64(len(chars))
				size := w
				if size < 1 {
					size = 1
				}
				for i, ch := range chars {
					cy := box.height - (yTop + float64(i)*leading + size*0.5)
					*stamps = append(*stamps, textStamp{page: page, text: string(ch), x: x0 + size*0.5, y: cy, size: size})
				}
				continue
			}
			if s.Type == "table" {
				n := 1
				if s.HTML != "" {
					n = len(trTag.FindAllString(s.HTML, -1))
					if n < 1 {
						n = 1
					}
				}
				lines := splitRunes(text, n)
				lineH := h / float64(len(lines))
				size := lineH * 0.78
				if size < 1 {
					size = 1
				}
				for i, line := range lines {
					part := strings.TrimSpace(line)
					if part == "" {
						continue
					}
					cy := box.height - (yTop + (float64(i)+0.5)*lineH)
					*stamps = append(*stamps, textStamp{page: page, text: part, x: x0 + w*0.5, y: cy, size: size})
				}
				continue
			}
			size := h
			if size < 1 {
				size = 1
			}
			*stamps = append(*stamps, textStamp{
				page: page,
				text: text,
				x:    x0 + w*0.5,
				y:    box.height - (yTop + h*0.5),
				size: size,
			})
		}
	}
}

func canvasRect(box pageBox, bbox []float64) (x, y, w, h float64) {
	x0, y0, x1, y1 := bbox[0], bbox[1], bbox[2], bbox[3]
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	if y1 < y0 {
		y0, y1 = y1, y0
	}
	return x0, y0, x1 - x0, y1 - y0
}

func splitRunes(text string, n int) []string {
	if n <= 1 {
		return []string{text}
	}
	chars := []rune(text)
	if len(chars) == 0 {
		return make([]string, n)
	}
	base, rem := len(chars)/n, len(chars)%n
	out := make([]string, 0, n)
	idx := 0
	for i := 0; i < n; i++ {
		take := base
		if i < rem {
			take++
		}
		out = append(out, string(chars[idx:idx+take]))
		idx += take
	}
	return out
}

func tablePlain(s span) string {
	if text := strings.TrimSpace(spanText(s)); text != "" {
		return text
	}
	if strings.TrimSpace(s.HTML) != "" {
		t := tagRe.ReplaceAllString(s.HTML, " ")
		t = html.UnescapeString(t)
		return strings.Join(strings.Fields(t), " ")
	}
	return ""
}

func prepareCJKFont(explicit string) (string, error) {
	fontMu.Lock()
	defer fontMu.Unlock()
	if fontName != "" {
		return fontName, nil
	}
	_ = model.NewDefaultConfiguration()
	before := map[string]bool{}
	for _, name := range font.UserFontNames() {
		before[name] = true
	}
	var candidates []string
	if strings.TrimSpace(explicit) != "" {
		candidates = append(candidates, explicit)
	}
	if path := strings.TrimSpace(os.Getenv("AH21_CJK_FONT")); path != "" {
		candidates = append(candidates, path)
	}
	windir := os.Getenv("WINDIR")
	if windir == "" {
		windir = `C:\Windows`
	}
	for _, name := range []string{"simhei.ttf", "simsun.ttc", "msyh.ttc", "msyhbd.ttc"} {
		candidates = append(candidates, filepath.Join(windir, "Fonts", name))
	}
	for _, path := range candidates {
		st, err := os.Stat(path)
		if err != nil || st.IsDir() {
			continue
		}
		_ = api.InstallFonts([]string{path})
		for _, name := range font.UserFontNames() {
			if !before[name] {
				fontName = name
				return fontName, nil
			}
		}
	}
	for _, name := range font.UserFontNames() {
		fontName = name
		return fontName, nil
	}
	return "", fmt.Errorf("没有可用的 CJK 字体，请设置 AH21_CJK_FONT 指向 .ttf 或 .ttc 文件")
}

func boxesFromMiddle(doc layerDoc) []pageBox {
	var pages []pageBox
	for _, page := range doc.PdfInfo {
		if len(page.PageSize) < 2 || page.PageSize[0] <= 0 || page.PageSize[1] <= 0 {
			continue
		}
		pages = append(pages, pageBox{width: page.PageSize[0], height: page.PageSize[1]})
	}
	return pages
}
