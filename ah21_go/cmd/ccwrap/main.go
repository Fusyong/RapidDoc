// ccwrap 在 gcc 生成 bigobj 时把它转成 Go cgo 能读的普通 COFF。
// 用法：CC=ccwrap.exe，PATH 里要能找到真正的 gcc.exe 和 objcopy.exe。
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	gcc, err := findTool("gcc.exe")
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(1)
	}
	cmd := exec.Command(gcc, os.Args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			os.Exit(exit.ExitCode())
		}
		os.Exit(1)
	}
	out := outputPath(os.Args[1:])
	if !strings.HasSuffix(strings.ToLower(out), ".o") || !isBigObj(out) {
		return
	}
	objcopy, err := findTool("objcopy.exe")
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(1)
	}
	tmp := out + ".coff"
	conv := exec.Command(objcopy, "-O", "pe-x86-64", out, tmp)
	conv.Stdout = os.Stdout
	conv.Stderr = os.Stderr
	if err = conv.Run(); err != nil {
		os.Exit(1)
	}
	if err = os.Rename(tmp, out); err != nil {
		os.Remove(tmp)
		os.Exit(1)
	}
}

func outputPath(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-o" && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(a, "-o") && !strings.HasPrefix(a, "-O") {
			return a[2:]
		}
	}
	return ""
}

func isBigObj(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	if _, err = f.Read(magic[:]); err != nil {
		return false
	}
	return magic == [4]byte{0x00, 0x00, 0xFF, 0xFF}
}

func findTool(name string) (string, error) {
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		candidate := filepath.Join(dir, name)
		if sameFile(candidate, self) {
			continue
		}
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate, nil
		}
	}
	return "", os.ErrNotExist
}

func sameFile(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.EqualFold(aa, bb)
}
