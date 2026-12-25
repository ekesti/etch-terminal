package view

import (
	"runtime"
	"strings"

	"ekesti.dev/etch/sys/clipboard"
)

func safeReadClipboard() (out string) {
	defer func() { _ = recover() }()
	return clipboard.ReadText()
}

func safeWriteClipboard(txt string) {
	defer func() { _ = recover() }()
	clipboard.WriteText(txt)
}

// QuoteShellPath quotes a filesystem path safely for pasting into a shell
// command line (POSIX single-quote escaping on Unix, double-quote on Windows).
func QuoteShellPath(path string) string {
	if path == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		if !strings.ContainsAny(path, " \t\"'&|<>^%") {
			return path
		}
		return `"` + strings.ReplaceAll(path, `"`, `\"`) + `"`
	}
	if !strings.ContainsAny(path, " \t\n\r'\"\\$`!*?()[]{}<>|&;~#") {
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}
