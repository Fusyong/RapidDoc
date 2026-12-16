// 与 gui_ah21.py 相同的入口：选文件、method、lang，写出带页码和脚注的 Markdown，以及可检索的双层 PDF。
// 解析走官方 Go SDK，运行时不再需要 Python。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	ah21 "github.com/Fusyong/RapidDoc/ah21_go"
	rapiddoc "github.com/RapidAI/RapidDoc/bindings/go"
)

func main() {
	method := flag.String("method", "auto", "auto、txt 或 ocr")
	lang := flag.String("lang", "ch", "语言代码，例如 ch、en")
	output := flag.String("output", "", "输出目录")
	font := flag.String("font", "", "双层 PDF 使用的字体，默认读 AH21_CJK_FONT 或系统字体")
	flag.Parse()
	if flag.NArg() > 0 {
		if err := run(*output, *method, *lang, *font, flag.Args(), func(line string) {
			fmt.Println(line)
		}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := runWindow(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(output, method, lang, font string, paths []string, log func(string)) error {
	if output == "" {
		return fmt.Errorf("请指定输出目录")
	}
	if len(paths) == 0 {
		return fmt.Errorf("请指定输入文件")
	}
	switch method {
	case "auto", "txt", "ocr":
	default:
		return fmt.Errorf("method 只能是 auto、txt 或 ocr")
	}
	if err := os.MkdirAll(output, 0o755); err != nil {
		return err
	}
	log("正在加载引擎。首次运行会下载原生库和模型，请保持联网。")
	engine, err := rapiddoc.New(rapiddoc.Config{
		Options: rapiddoc.Options{"device": "cpu", "lang": lang},
	})
	if err != nil {
		return err
	}
	defer engine.Close()

	for _, path := range paths {
		log("开始：" + path)
		result, err := engine.Parse(path, rapiddoc.Options{
			"parse_method":   method,
			"lang":           lang,
			"draw_layout":    true,
			"image_dir_name": "images",
		}, func(event rapiddoc.Event) error {
			if event.Stage != "" {
				log(event.Stage)
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		doc := ah21.Output{
			Directory:        output,
			SourceName:       result.SourceName,
			Method:           result.ParseMethod,
			MiddleJSON:       result.MiddleJSON,
			ContentList:      result.ContentListJSON,
			Images:           result.Images,
			Drawings:         result.Drawings,
			FontPath:         font,
			IncludeFootnotes: true,
			IncludePageMarks: true,
		}
		if strings.EqualFold(filepath.Ext(path), ".pdf") {
			doc.OriginalPDF, err = os.ReadFile(path)
			if err != nil {
				return err
			}
		}
		dir, err := doc.Write()
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		log("完成：" + dir)
	}
	return nil
}
