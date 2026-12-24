package main

import (
	"context"
	"strings"
	"testing"
)

// Bad tool input is answered with an error result before the database is touched.
func TestRunAssistantToolRejectsBadInput(t *testing.T) {
	a := &App{}
	for _, tc := range []struct {
		name, tool, input, want string
	}{
		{"unknown tool", "delete_everything", `{"query":"x"}`, "Неизвестный инструмент"},
		{"broken json", newsToolName, `{"query":`, "INVALID_JSON"},
		{"empty query", newsToolName, `{"query":"  "}`, "Пустой запрос"},
		{"only punctuation", newsToolName, `{"query":"%_!?"}`, "Пустой запрос"},
		{"no query field", newsToolName, `{}`, "Пустой запрос"},
	} {
		text, isErr, titles := a.runAssistantTool(context.Background(), tc.tool, tc.input, "ru")
		if !isErr || !strings.Contains(text, tc.want) || titles != nil {
			t.Errorf("%s: got (%q, %v, %v), want an error containing %q", tc.name, text, isErr, titles, tc.want)
		}
	}
}
