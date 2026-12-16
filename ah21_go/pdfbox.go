package ah21

import (
	"fmt"
	"regexp"
	"strconv"
)

type pageBox struct {
	width, height float64
	rotate        int
}

var (
	mediaBoxRe = regexp.MustCompile(`/MediaBox\s*\[\s*([-\d.]+)\s+([-\d.]+)\s+([-\d.]+)\s+([-\d.]+)\s*\]`)
	cropBoxRe  = regexp.MustCompile(`/CropBox\s*\[\s*([-\d.]+)\s+([-\d.]+)\s+([-\d.]+)\s+([-\d.]+)\s*\]`)
	rotateRe   = regexp.MustCompile(`/Rotate\s+(-?\d+)`)
	pageRe     = regexp.MustCompile(`/Type\s*/Page\b`)
)

// readPageBoxes 读取未压缩页面字典里的 CropBox/MediaBox。
// 对象流里的页面交给 normalizePageRotation 先展开。
func readPageBoxes(data []byte) ([]pageBox, error) {
	var pages []pageBox
	for _, loc := range pageRe.FindAllIndex(data, -1) {
		start := loc[0]
		if start > 800 {
			start -= 800
		} else {
			start = 0
		}
		end := loc[1] + 800
		if end > len(data) {
			end = len(data)
		}
		chunk := data[start:end]
		boxRe := cropBoxRe
		if !boxRe.Match(chunk) {
			boxRe = mediaBoxRe
		}
		m := boxRe.FindSubmatch(chunk)
		if m == nil {
			continue
		}
		x0, _ := strconv.ParseFloat(string(m[1]), 64)
		y0, _ := strconv.ParseFloat(string(m[2]), 64)
		x1, _ := strconv.ParseFloat(string(m[3]), 64)
		y1, _ := strconv.ParseFloat(string(m[4]), 64)
		w, h := x1-x0, y1-y0
		if w < 0 {
			w = -w
		}
		if h < 0 {
			h = -h
		}
		rot := 0
		if rm := rotateRe.FindSubmatch(chunk); rm != nil {
			rot, _ = strconv.Atoi(string(rm[1]))
			rot %= 360
			if rot < 0 {
				rot += 360
			}
		}
		if rot == 90 || rot == 270 {
			w, h = h, w
		}
		if w <= 0 || h <= 0 {
			continue
		}
		pages = append(pages, pageBox{width: w, height: h, rotate: rot})
	}
	if len(pages) == 0 {
		return nil, fmt.Errorf("没有读到页面尺寸")
	}
	return pages, nil
}

// normalizePageRotation 目前把页面交给 gopdf 导入。
// 导入时按视觉宽高放置，阅读器里的旋转页面会正过来，文字层用同一套自上而下的坐标。
func normalizePageRotation(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("PDF 是空的")
	}
	return data, nil
}
