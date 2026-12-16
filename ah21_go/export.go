package ah21

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Output 是一次解析要落盘的内容。Markdown 由 middle JSON 重新生成，带页码和脚注。
type Output struct {
	Directory        string
	SourceName       string
	Method           string
	MiddleJSON       []byte
	ContentList      []byte
	Images           map[string][]byte
	Drawings         map[string][]byte
	OriginalPDF      []byte
	FontPath         string
	IgnoreBlockTypes []string
	IncludeFootnotes bool
	IncludePageMarks bool
}

// Write 按 Python 版的目录写成 输出/文件名/method/。
func (o Output) Write() (string, error) {
	name := safeName(o.SourceName)
	method := safeName(o.Method)
	if method == "" {
		method = "auto"
	}
	dir := filepath.Join(o.Directory, name, method)
	if err := os.MkdirAll(filepath.Join(dir, "images"), 0o755); err != nil {
		return "", err
	}
	markdown, err := MarkdownFromMiddle(o.MiddleJSON, "images", o.IncludeFootnotes, o.IncludePageMarks)
	if err != nil {
		return "", err
	}
	files := map[string][]byte{
		name + ".md":                []byte(markdown),
		name + "_middle.json":       o.MiddleJSON,
		name + "_content_list.json": o.ContentList,
	}
	if len(o.OriginalPDF) > 0 {
		files[name+"_origin.pdf"] = o.OriginalPDF
	}
	for filename, data := range files {
		if err = os.WriteFile(filepath.Join(dir, filename), data, 0o644); err != nil {
			return "", err
		}
	}
	for imageName, data := range o.Images {
		if err = writeInside(dir, filepath.Join("images", imageName), data); err != nil {
			return "", err
		}
	}
	for drawingName, data := range o.Drawings {
		if err = os.WriteFile(filepath.Join(dir, name+"_"+drawingName+".pdf"), data, 0o644); err != nil {
			return "", err
		}
	}
	if len(o.OriginalPDF) > 0 {
		if err = CreateLayeredPDF(o.OriginalPDF, o.MiddleJSON, filepath.Join(dir, name+"_layered.pdf"), o.FontPath, o.IgnoreBlockTypes); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func writeInside(root, name string, data []byte) error {
	target := filepath.Join(root, name)
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("拒绝写出目录外的文件: %s", name)
	}
	if err = os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o644)
}

func safeName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, string(filepath.Separator), "_")
	name = strings.ReplaceAll(name, "/", "_")
	if name == "" || name == "." || name == ".." {
		return "document"
	}
	return name
}
