package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestSearchPatterns(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"", []string{}},
		{"   ", []string{}},
		// lower case, one pattern per word, one-letter words dropped
		{"Закон о СМИ", []string{"%закон%", "%сми%"}},
		// the changing ending goes, so other forms of the word match too
		{"журналисты", []string{"%журналист%"}},
		{"давлении", []string{"%давлен%"}},
		{"свобода слова", []string{"%свобод%", "%слов%"}},
		// short words and Latin words keep their ending
		{"медиа", []string{"%меди%"}},
		{"Kloop news", []string{"%kloop%", "%news%"}},
		// Kyrgyz letters count as letters and as endings
		{"Жогорку Кеңеш", []string{"%жогорк%", "%кеңеш%"}},
		// punctuation and LIKE wildcards split words and never reach the pattern
		{"100%_фейк\\ ИИ-ассистент", []string{"%100%", "%фейк%", "%ии%", "%ассистент%"}},
		// repeated words collapse
		{"фейк фейк", []string{"%фейк%"}},
		// only one-letter words: keep them rather than search for nothing
		{"в и", []string{"%в%", "%и%"}},
	} {
		if got := searchPatterns(tc.query); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("searchPatterns(%q) = %q, want %q", tc.query, got, tc.want)
		}
	}
}

func TestSearchPatternsLimits(t *testing.T) {
	if got := searchPatterns(strings.Repeat("слово", 10) + strings.Repeat(" ab", 20)); len(got) > searchMaxWords {
		t.Errorf("want at most %d patterns, got %d", searchMaxWords, len(got))
	}
	words := strings.Fields("один два три четыре пять шесть семь восемь девять десять")
	if got := searchPatterns(strings.Join(words, " ")); len(got) != searchMaxWords {
		t.Errorf("want %d patterns, got %d: %q", searchMaxWords, len(got), got)
	}
	if got := searchPatterns(""); got == nil {
		t.Error("an empty query must give an empty array, not nil (NULL matches nothing in SQL)")
	}
}
