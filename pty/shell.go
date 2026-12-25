package pty

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// DefaultShell detects the user's preferred interactive shell for the current OS.
func DefaultShell() (program string, args []string) {
	if runtime.GOOS == "windows" {
		for _, candidate := range []string{"pwsh.exe", "powershell.exe"} {
			if path, err := exec.LookPath(candidate); err == nil {
				return path, nil
			}
		}
		if comspec := os.Getenv("COMSPEC"); comspec != "" {
			return comspec, nil
		}
		return "cmd.exe", nil
	}

	if sh := strings.TrimSpace(os.Getenv("SHELL")); sh != "" {
		if info, err := os.Stat(sh); err == nil && !info.IsDir() {
			return sh, []string{"-l"}
		}
	}
	for _, candidate := range []string{"/bin/zsh", "/bin/bash", "/bin/sh"} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "/bin/sh", nil
}

// BuildEnv merges os.Environ(), default terminal environment variables
// (TERM=xterm-256color, COLORTERM=truecolor, TERM_PROGRAM=etch-terminal), and
// caller-supplied overrides without duplicate keys.
func BuildEnv(extra []string) []string {
	return mergeEnv(os.Environ(), []string{
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"TERM_PROGRAM=etch-terminal",
	}, extra)
}

func mergeEnv(base, defaults, overrides []string) []string {
	caseInsensitive := runtime.GOOS == "windows"
	normalizeKey := func(k string) string {
		if caseInsensitive {
			return strings.ToUpper(k)
		}
		return k
	}

	index := make(map[string]int, len(base)+len(defaults)+len(overrides))
	out := make([]string, 0, len(base)+len(defaults)+len(overrides))

	set := func(entry string, overwrite bool) {
		k, _, ok := strings.Cut(entry, "=")
		if !ok || k == "" {
			return
		}
		nk := normalizeKey(k)
		if pos, exists := index[nk]; exists {
			if overwrite {
				out[pos] = entry
			}
			return
		}
		index[nk] = len(out)
		out = append(out, entry)
	}

	for _, e := range base {
		set(e, true)
	}
	for _, e := range defaults {
		set(e, true)
	}
	for _, e := range overrides {
		set(e, true)
	}
	return out
}
