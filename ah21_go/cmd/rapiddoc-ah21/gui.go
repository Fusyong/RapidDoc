package main

import (
	"path/filepath"
	"strings"
	"sync"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
)

func runWindow() error {
	var (
		mw         *walk.MainWindow
		filesEdit  *walk.TextEdit
		outputEdit *walk.LineEdit
		logEdit    *walk.TextEdit
		methodBox  *walk.ComboBox
		langBox    *walk.ComboBox
		runBtn     *walk.PushButton
		paths      []string
		mu         sync.Mutex
		running    bool
	)
	methods := []string{"auto", "txt", "ocr"}
	langs := []string{"ch", "chinese_cht", "en", "korean", "japan", "ta", "te", "ka"}

	appendLog := func(line string) {
		mw.Synchronize(func() {
			logEdit.AppendText(line + "\r\n")
		})
	}

	_, err := MainWindow{
		AssignTo: &mw,
		Title:    "RapidDoc ah21",
		MinSize:  Size{Width: 560, Height: 420},
		Size:     Size{Width: 640, Height: 480},
		Layout:   VBox{},
		Children: []Widget{
			Composite{
				Layout: HBox{},
				Children: []Widget{
					Label{Text: "输入文件"},
					HSpacer{},
					PushButton{
						Text: "选择…",
						OnClicked: func() {
							dlg := new(walk.FileDialog)
							dlg.Title = "选择要解析的文件"
							dlg.Filter = "文档 (*.pdf;*.docx;*.doc)|*.pdf;*.docx;*.doc;*.ppt;*.pptx;*.xls;*.xlsx;*.png;*.jpg;*.jpeg|所有文件 (*.*)|*.*"
							ok, dlgErr := dlg.ShowOpenMultiple(mw)
							if dlgErr != nil || !ok {
								return
							}
							paths = append([]string{}, dlg.FilePaths...)
							names := make([]string, len(paths))
							for i, path := range paths {
								names[i] = filepath.Base(path)
							}
							_ = filesEdit.SetText("已选 " + itoa(len(paths)) + " 个：" + strings.Join(names, "；"))
							if strings.TrimSpace(outputEdit.Text()) == "" && len(paths) > 0 {
								_ = outputEdit.SetText(filepath.Dir(paths[0]))
							}
						},
					},
					PushButton{
						Text: "清空",
						OnClicked: func() {
							paths = nil
							_ = filesEdit.SetText("（未选择）")
						},
					},
				},
			},
			TextEdit{AssignTo: &filesEdit, ReadOnly: true, Text: "（未选择）"},
			Composite{
				Layout: HBox{},
				Children: []Widget{
					Label{Text: "method"},
					ComboBox{AssignTo: &methodBox, Model: methods, CurrentIndex: 0, MaxSize: Size{Width: 120}},
					Label{Text: "lang"},
					ComboBox{AssignTo: &langBox, Model: langs, CurrentIndex: 0, MaxSize: Size{Width: 140}},
					HSpacer{},
				},
			},
			Composite{
				Layout: HBox{},
				Children: []Widget{
					Label{Text: "输出目录"},
					LineEdit{AssignTo: &outputEdit},
					PushButton{
						Text: "浏览…",
						OnClicked: func() {
							dlg := new(walk.FileDialog)
							dlg.Title = "选择输出目录"
							ok, dlgErr := dlg.ShowBrowseFolder(mw)
							if dlgErr != nil || !ok {
								return
							}
							_ = outputEdit.SetText(dlg.FilePath)
						},
					},
				},
			},
			Composite{
				Layout: HBox{},
				Children: []Widget{
					PushButton{
						AssignTo: &runBtn,
						Text:     "开始处理",
						OnClicked: func() {
							mu.Lock()
							if running {
								mu.Unlock()
								walk.MsgBox(mw, "提示", "正在处理中，请稍候。", walk.MsgBoxIconInformation)
								return
							}
							if len(paths) == 0 {
								mu.Unlock()
								walk.MsgBox(mw, "提示", "请先选择输入文件。", walk.MsgBoxIconWarning)
								return
							}
							output := strings.TrimSpace(outputEdit.Text())
							if output == "" {
								mu.Unlock()
								walk.MsgBox(mw, "提示", "请指定输出目录。", walk.MsgBoxIconWarning)
								return
							}
							method := methods[methodBox.CurrentIndex()]
							lang := langs[langBox.CurrentIndex()]
							files := append([]string{}, paths...)
							running = true
							mu.Unlock()
							runBtn.SetEnabled(false)
							appendLog("开始：method=" + method + " lang=" + lang)
							appendLog("首次运行若在下载模型，请保持联网并耐心等待。")
							go func() {
								err := run(output, method, lang, "", files, appendLog)
								mw.Synchronize(func() {
									mu.Lock()
									running = false
									mu.Unlock()
									runBtn.SetEnabled(true)
									if err != nil {
										logEdit.AppendText("失败：" + err.Error() + "\r\n")
										walk.MsgBox(mw, "失败", err.Error(), walk.MsgBoxIconError)
										return
									}
									logEdit.AppendText("全部完成\r\n")
									walk.MsgBox(mw, "完成", "处理结束，请查看输出目录。", walk.MsgBoxIconInformation)
								})
							}()
						},
					},
					Label{Text: "首次运行需联网下载模型，可能较久。"},
				},
			},
			Label{Text: "日志"},
			TextEdit{AssignTo: &logEdit, ReadOnly: true, VScroll: true},
		},
	}.Run()
	return err
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}
