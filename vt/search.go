package vt

import (
	"fmt"
	"regexp"
)

// SearchOptions controls plain-text and regular-expression terminal search.
type SearchOptions struct {
	// Regex interprets the query as a Go RE2 regular expression instead of a
	// literal string.
	Regex bool
	// CaseSensitive disables case-insensitive matching when true.
	CaseSensitive bool
	// WholeWord wraps the query in word boundaries (\b...\b).
	WholeWord bool
}

// Match identifies a single search hit in unified buffer coordinates.
// Start is the first cell and End is the last cell (both inclusive).
type Match struct {
	Start Pos
	End   Pos
	Text  string
}

// SearchStatus tracks search matches and active-match navigation state.
type SearchStatus struct {
	Query   string
	Options SearchOptions
	Matches []Match
	Active  int // 0-based index into Matches, or -1 when empty
}

// Total returns the number of matches.
func (s *SearchStatus) Total() int {
	if s == nil {
		return 0
	}
	return len(s.Matches)
}

// ActiveMatch returns the currently highlighted match, if any.
func (s *SearchStatus) ActiveMatch() (Match, bool) {
	if s == nil || s.Active < 0 || s.Active >= len(s.Matches) {
		return Match{}, false
	}
	return s.Matches[s.Active], true
}

// SetMatches replaces the matches and initializes or clamps Active.
// When the query/options change or no matches were previously active, Active
// starts at the newest (bottom-most) match.
func (s *SearchStatus) SetMatches(query string, opts SearchOptions, matches []Match) {
	resetActive := len(s.Matches) == 0 || s.Query != query || s.Options != opts
	s.Query = query
	s.Options = opts
	s.Matches = matches
	if len(matches) == 0 {
		s.Active = -1
		return
	}
	if resetActive || s.Active < 0 || s.Active >= len(matches) {
		s.Active = len(matches) - 1
	}
}

// Next advances Active to the next match (wrapping around) and returns it.
func (s *SearchStatus) Next() (Match, bool) {
	if s == nil || len(s.Matches) == 0 {
		return Match{}, false
	}
	s.Active = (s.Active + 1) % len(s.Matches)
	return s.Matches[s.Active], true
}

// Prev moves Active to the previous match (wrapping around) and returns it.
func (s *SearchStatus) Prev() (Match, bool) {
	if s == nil || len(s.Matches) == 0 {
		return Match{}, false
	}
	s.Active--
	if s.Active < 0 {
		s.Active = len(s.Matches) - 1
	}
	return s.Matches[s.Active], true
}

// CompileSearch compiles query and opts into a regular expression suitable for
// searching terminal rows. Returns (nil, nil) for an empty query.
func CompileSearch(query string, opts SearchOptions) (*regexp.Regexp, error) {
	if query == "" {
		return nil, nil
	}
	pat := query
	if !opts.Regex {
		pat = regexp.QuoteMeta(pat)
	}
	if opts.WholeWord {
		pat = `\b(?:` + pat + `)\b`
	}
	if !opts.CaseSensitive {
		pat = `(?i)` + pat
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return nil, fmt.Errorf("vt: invalid search pattern %q: %w", query, err)
	}
	return re, nil
}
