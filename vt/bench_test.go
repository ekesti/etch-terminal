package vt_test

import (
	"fmt"
	"strings"
	"testing"

	"ekesti.dev/etch-terminal/vt"
)

func BenchmarkWriteASCII(b *testing.B) {
	term := vt.New(vt.Options{Cols: 120, Rows: 40})
	defer term.Close()
	chunk := []byte(strings.Repeat("The quick brown fox jumps over the lazy dog 0123456789.\r\n", 64))
	b.SetBytes(int64(len(chunk)))
	b.ResetTimer()
	for b.Loop() {
		_, _ = term.Write(chunk)
	}
}

func BenchmarkWriteANSIStyled(b *testing.B) {
	term := vt.New(vt.Options{Cols: 120, Rows: 40})
	defer term.Close()
	chunk := []byte(strings.Repeat("\x1b[1;38;2;120;200;255mINFO\x1b[0m \x1b[32mworker\x1b[0m processed 1024 items in 1.2ms\r\n", 32))
	b.SetBytes(int64(len(chunk)))
	b.ResetTimer()
	for b.Loop() {
		_, _ = term.Write(chunk)
	}
}

func BenchmarkSnapshotSteady(b *testing.B) {
	term := vt.New(vt.Options{Cols: 120, Rows: 40})
	defer term.Close()
	for i := 0; i < 40; i++ {
		_, _ = fmt.Fprintf(term, "row %02d: %s\r\n", i, strings.Repeat("abc", 30))
	}
	var snap vt.Snapshot
	term.SnapshotInto(&snap)
	b.ResetTimer()
	for b.Loop() {
		term.SnapshotInto(&snap)
	}
}

func BenchmarkSnapshotDirtySingleRow(b *testing.B) {
	term := vt.New(vt.Options{Cols: 120, Rows: 40})
	defer term.Close()
	for i := 0; i < 40; i++ {
		_, _ = fmt.Fprintf(term, "row %02d: %s\r\n", i, strings.Repeat("abc", 30))
	}
	var snap vt.Snapshot
	term.SnapshotInto(&snap)
	update := []byte("\x1b[1;1Hupdated-row-0")
	b.ResetTimer()
	for b.Loop() {
		_, _ = term.Write(update)
		term.SnapshotInto(&snap)
	}
}

func BenchmarkSearchScrollback(b *testing.B) {
	term := vt.New(vt.Options{Cols: 100, Rows: 30, ScrollbackLines: 2000})
	defer term.Close()
	for i := 0; i < 1500; i++ {
		_, _ = fmt.Fprintf(term, "log entry %04d: status=ok host=node-%02d.local\r\n", i, i%32)
	}
	b.ResetTimer()
	for b.Loop() {
		_ = term.Search("node-17", vt.SearchOptions{})
	}
}
