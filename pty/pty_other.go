//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !solaris && !windows

package pty

func startPlatform(Config) (PTY, error) {
	return nil, ErrUnsupported
}
