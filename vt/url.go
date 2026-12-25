package vt

import (
	"regexp"
	"strconv"
	"strings"
)

// LinkKind classifies how a clickable terminal link was detected.
type LinkKind uint8

const (
	// LinkOSC8 is an explicit OSC 8 terminal hyperlink.
	LinkOSC8 LinkKind = iota
	// LinkURL is an auto-detected URL (http, https, ftp, file, mailto).
	LinkURL
	// LinkFilePath is an auto-detected local file path (optionally with :line:col or #Lline).
	LinkFilePath
	// LinkCustom is a link returned by a user-supplied LinkProvider.
	LinkCustom
)

// LinkSpan describes a clickable span on a single buffer row.
type LinkSpan struct {
	Kind     LinkKind
	Row      int
	StartCol int
	EndCol   int // inclusive column index
	URL      string
	Path     string // populated for LinkFilePath
	Line     int    // 1-based line number if parsed from :line or #Lline (0 if absent)
	Col      int    // 1-based column number if parsed from :line:col (0 if absent)
	Explicit bool   // true for LinkOSC8
}

// URLSpan is an alias for LinkSpan for convenience.
type URLSpan = LinkSpan

// LinkProvider allows host applications to detect custom links in a row's text.
// Returned spans should set StartCol and EndCol (inclusive column indices) and URL.
type LinkProvider func(bufRow int, rowText string) []LinkSpan

// urlPattern matches common clickable terminal URLs (http/https/file/ftp/mailto).
var urlPattern = regexp.MustCompile(`(?i)(?:(?:https?|ftp|file)://[^\s<>"{}|\\^\x60\[\]]+|mailto:[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,})`)

// filePathPattern matches Unix/relative file paths with optional :line[:col] or #Lline[:col] anchors.
// Requires either a path separator with a recognizable prefix (/, ./, ../, ~/) or an extension with :line / #Lline.
var filePathPattern = regexp.MustCompile(`(?:(?:~|\.\.?|)/[A-Za-z0-9._@+\-/]+|[A-Za-z0-9._\-]+(?:/[A-Za-z0-9._@+\-]+)+\.[A-Za-z0-9]+)(?::\d+(?::\d+)?|#L\d+(?:C\d+)?)?`)

// detectLinksInCells scans a row of cells for explicit OSC 8 links, auto-detected
// URLs, file paths, and optional custom provider links. Earlier categories take
// precedence when columns overlap.
func detectLinksInCells(bufRow int, cells []Cell, provider LinkProvider) []LinkSpan {
	if len(cells) == 0 {
		return nil
	}

	var spans []LinkSpan

	// 1. Collect explicit OSC 8 hyperlink runs first.
	for col := 0; col < len(cells); {
		link := cells[col].Link
		if link.IsEmpty() {
			col++
			continue
		}
		start := col
		col++
		for col < len(cells) && (cells[col].Continuation || cells[col].Link == link) {
			col++
		}
		spans = append(spans, LinkSpan{
			Kind:     LinkOSC8,
			Row:      bufRow,
			StartCol: start,
			EndCol:   col - 1,
			URL:      link.URL,
			Explicit: true,
		})
	}

	// 2. Build plain text with byte-offset -> column mapping.
	var sb strings.Builder
	sb.Grow(len(cells))
	colEnds := make([]int, len(cells))
	for i, c := range cells {
		if !c.Continuation {
			if c.Content == "" {
				sb.WriteByte(' ')
			} else {
				sb.WriteString(c.Content)
			}
		}
		colEnds[i] = sb.Len()
	}
	text := sb.String()

	// 3. Auto-detect URLs.
	for _, loc := range urlPattern.FindAllStringIndex(text, -1) {
		raw := text[loc[0]:loc[1]]
		trimmed := trimURLTrailingPunct(raw)
		if len(trimmed) == 0 {
			continue
		}
		endByte := loc[0] + len(trimmed)
		startCol := byteOffsetToCol(colEnds, loc[0])
		endCol := byteOffsetToCol(colEnds, endByte-1)
		for endCol+1 < len(cells) && cells[endCol+1].Continuation {
			endCol++
		}
		if overlapsAny(spans, startCol, endCol) {
			continue
		}
		spans = append(spans, LinkSpan{
			Kind:     LinkURL,
			Row:      bufRow,
			StartCol: startCol,
			EndCol:   endCol,
			URL:      trimmed,
		})
	}

	// 4. Auto-detect local file paths (with optional :line:col or #Lline).
	for _, loc := range filePathPattern.FindAllStringIndex(text, -1) {
		// Ensure boundary on left (start of line or whitespace/quote/paren/bracket/colon).
		if loc[0] > 0 && !isPathLeftBoundary(text[loc[0]-1]) {
			continue
		}
		raw := text[loc[0]:loc[1]]
		trimmed := trimURLTrailingPunct(raw)
		if len(trimmed) < 2 || trimmed == "/" || trimmed == "./" || trimmed == "../" || trimmed == "~/" {
			continue
		}
		path, line, col := parseFilePathAnchor(trimmed)
		// Avoid matching bare "/foo" words unless they have at least two path segments, an extension, or a line anchor.
		if !looksLikeFilePath(path, line > 0) {
			continue
		}
		endByte := loc[0] + len(trimmed)
		startCol := byteOffsetToCol(colEnds, loc[0])
		endCol := byteOffsetToCol(colEnds, endByte-1)
		for endCol+1 < len(cells) && cells[endCol+1].Continuation {
			endCol++
		}
		if overlapsAny(spans, startCol, endCol) {
			continue
		}
		spans = append(spans, LinkSpan{
			Kind:     LinkFilePath,
			Row:      bufRow,
			StartCol: startCol,
			EndCol:   endCol,
			URL:      trimmed,
			Path:     path,
			Line:     line,
			Col:      col,
		})
	}

	// 5. Optional custom link provider.
	if provider != nil {
		for _, custom := range provider(bufRow, text) {
			if custom.StartCol < 0 || custom.EndCol >= len(cells) || custom.StartCol > custom.EndCol || custom.URL == "" {
				continue
			}
			if overlapsAny(spans, custom.StartCol, custom.EndCol) {
				continue
			}
			custom.Row = bufRow
			if custom.Kind == LinkOSC8 && !custom.Explicit {
				custom.Kind = LinkCustom
			}
			spans = append(spans, custom)
		}
	}

	return spans
}

func isPathLeftBoundary(b byte) bool {
	switch b {
	case ' ', '\t', '"', '\'', '(', '[', '{', '<', ',', ';', '=':
		return true
	}
	return false
}

func looksLikeFilePath(path string, hasLine bool) bool {
	if hasLine {
		return true
	}
	if strings.HasPrefix(path, "./") || strings.HasPrefix(path, "../") || strings.HasPrefix(path, "~/") {
		return len(path) > 2
	}
	// Require at least two segments or a file extension for root-relative /foo/bar paths.
	if strings.Count(path, "/") >= 2 {
		return true
	}
	base := path
	if idx := strings.LastIndexByte(path, '/'); idx >= 0 {
		base = path[idx+1:]
	}
	dot := strings.LastIndexByte(base, '.')
	return dot > 0 && dot < len(base)-1
}

func parseFilePathAnchor(s string) (path string, line, col int) {
	if idx := strings.LastIndex(s, "#L"); idx > 0 {
		rest := s[idx+2:]
		if cIdx := strings.IndexByte(rest, 'C'); cIdx > 0 {
			if l, err := strconv.Atoi(rest[:cIdx]); err == nil {
				if c, err := strconv.Atoi(rest[cIdx+1:]); err == nil {
					return s[:idx], l, c
				}
			}
		} else if l, err := strconv.Atoi(rest); err == nil {
			return s[:idx], l, 0
		}
	}

	// Check trailing :line:col or :line.
	if lastColon := strings.LastIndexByte(s, ':'); lastColon > 0 {
		if n1, err := strconv.Atoi(s[lastColon+1:]); err == nil && n1 > 0 {
			prefix := s[:lastColon]
			if prevColon := strings.LastIndexByte(prefix, ':'); prevColon > 0 {
				if n0, err := strconv.Atoi(prefix[prevColon+1:]); err == nil && n0 > 0 {
					return prefix[:prevColon], n0, n1
				}
			}
			return prefix, n1, 0
		}
	}
	return s, 0, 0
}

func byteOffsetToCol(colEnds []int, byteIdx int) int {
	lo, hi := 0, len(colEnds)-1
	for lo < hi {
		mid := (lo + hi) / 2
		if colEnds[mid] <= byteIdx {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func overlapsAny(spans []LinkSpan, startCol, endCol int) bool {
	for _, s := range spans {
		if startCol <= s.EndCol && endCol >= s.StartCol {
			return true
		}
	}
	return false
}

// trimURLTrailingPunct strips sentence-ending punctuation and unbalanced
// closing delimiters from the end of a regex-detected URL while preserving
// balanced parentheses/brackets (e.g. Wikipedia links).
func trimURLTrailingPunct(raw string) string {
	s := raw
	for len(s) > 0 {
		last := s[len(s)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?', '\'', '"':
			s = s[:len(s)-1]
		case ')':
			if strings.Count(s, ")") > strings.Count(s, "(") {
				s = s[:len(s)-1]
			} else {
				return s
			}
		case ']':
			if strings.Count(s, "]") > strings.Count(s, "[") {
				s = s[:len(s)-1]
			} else {
				return s
			}
		case '}':
			if strings.Count(s, "}") > strings.Count(s, "{") {
				s = s[:len(s)-1]
			} else {
				return s
			}
		default:
			return s
		}
	}
	return s
}
