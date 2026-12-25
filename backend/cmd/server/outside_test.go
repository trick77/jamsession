package main

import (
	"strings"
	"testing"
)

func TestReadable(t *testing.T) {
	const head = "Contents of https://example.org/words:\n"
	long := strings.Repeat("la la la\n", 2000)
	for name, tc := range map[string]struct {
		in   string
		want string
		ok   bool
	}{
		"a page":                   {head + "Der Zug fährt los\nNach Chur", "Der Zug fährt los\nNach Chur", true},
		"a page cut at its length": {head + long + "\n\n<error>Content truncated. Call the fetch tool with a start_index of 20000 to get more content.</error>", strings.TrimSpace(long), true},
		"no article found":         {head + "<error>Page failed to be simplified from HTML</error>", "", false},
		"nothing more":             {head + "<error>No more content available.</error>", "", false},
		"empty":                    {head, "", false},
		"a colon in the page":      {"Refrain:\nNach Chur", "Refrain:\nNach Chur", true},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := readable(tc.in)
			if got != tc.want || ok != tc.ok {
				t.Errorf("readable = %q, %v, want %q, %v", firstChars(got), ok, firstChars(tc.want), tc.ok)
			}
		})
	}
}

func firstChars(s string) string {
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}
