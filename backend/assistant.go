package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
	"github.com/anthropics/anthropic-sdk-go/v2/shared/constant"
)

const (
	maxHistory    = 20
	maxMessageLen = 8000
	maxRounds     = 8 // requests per answer: pause_turn continuations plus news searches
)

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (a *App) assistantChat(w http.ResponseWriter, r *http.Request) {
	if a.claude == nil {
		writeError(w, http.StatusServiceUnavailable, "assistant is not configured: set ANTHROPIC_API_KEY")
		return
	}
	var in struct {
		Messages []chatMessage `json:"messages"`
		Lang     string        `json:"lang"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if len(in.Messages) > maxHistory {
		in.Messages = in.Messages[len(in.Messages)-maxHistory:]
	}
	var msgs []anthropic.BetaMessageParam
	for _, m := range in.Messages {
		text := strings.TrimSpace(m.Content)
		if text == "" {
			continue
		}
		text = truncate(text, maxMessageLen)
		block := anthropic.NewBetaTextBlock(text)
		switch m.Role {
		case "user":
			msgs = append(msgs, anthropic.NewBetaUserMessage(block))
		case "assistant":
			msgs = append(msgs, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{Content: []anthropic.BetaContentBlockParamUnion{block}}})
		}
	}
	if len(msgs) == 0 || in.Messages[len(in.Messages)-1].Role != "user" {
		writeError(w, http.StatusBadRequest, "last message must be from the user")
		return
	}

	cfg, err := a.loadSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	system := []anthropic.BetaTextBlockParam{{Text: cfg.SystemPrompt + "\n\n" + verdictInstructions}}
	if cfg.SiteContext {
		siteText, _, _, err := a.siteContext(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "db error")
			return
		}
		// The site context is the large, rarely changing part: cache it between requests.
		system = append(system, anthropic.BetaTextBlockParam{Text: siteText, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()})
	}
	// After the cached block, so both languages share one cache entry.
	if in.Lang == "ky" {
		system = append(system, anthropic.BetaTextBlockParam{Text: "Пользователь выбрал на сайте кыргызский язык. Отвечай на кыргызском языке, если только пользователь сам не пишет на другом языке."})
	}
	// The date changes daily, so it also goes after the cached block.
	today := "Сегодня " + time.Now().Format("2006-01-02") + "."
	if cfg.SiteContext {
		today += " Материалы редакции даны выше; новости подключённых каналов Кыргызстана ищи инструментом " + newsToolName + "."
	}
	system = append(system, anthropic.BetaTextBlockParam{Text: today})

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no") // tell nginx not to buffer the stream
	w.WriteHeader(http.StatusOK)

	send := func(v map[string]any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
	}

	params := anthropic.BetaMessageNewParams{
		Model:        a.claudeModel,
		MaxTokens:    64000,
		System:       system,
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortMedium},
		Fallbacks:    anthropic.BetaFallbacksParamUnion{OfDefault: constant.ValueOf[constant.Default]()},
		Betas:        []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Messages:     msgs,
	}
	if cfg.SiteContext {
		params.Tools = append(params.Tools, newsToolParam())
	}
	if cfg.WebSearch {
		params.Tools = append(params.Tools, anthropic.BetaToolUnionParam{
			OfWebSearchTool20260209: &anthropic.BetaWebSearchTool20260209Param{MaxUses: param.NewOpt[int64](5)},
		})
	}

	// A turn can take several requests: the server-side web search may stop with pause_turn
	// (resend to let it continue), and a news search stops with tool_use (run it, send the result).
	wroteText := false // text already shown, so the next round's text starts a new paragraph
	for round := 0; ; round++ {
		if round == maxRounds {
			send(map[string]any{"type": "error", "error": "Ассистент не успел ответить, попробуйте спросить короче."})
			return
		}
		stream := a.claude.Beta.Messages.NewStreaming(r.Context(), params)
		var acc anthropic.BetaMessage
		roundText := false
		for stream.Next() {
			ev := stream.Current()
			_ = acc.Accumulate(ev)
			switch e := ev.AsAny().(type) {
			case anthropic.BetaRawContentBlockStartEvent:
				switch e.ContentBlock.AsAny().(type) {
				case anthropic.BetaServerToolUseBlock, anthropic.BetaToolUseBlock:
					send(map[string]any{"type": "search"})
				}
			case anthropic.BetaRawContentBlockDeltaEvent:
				if d, ok := e.Delta.AsAny().(anthropic.BetaTextDelta); ok {
					if !roundText && wroteText {
						send(map[string]any{"type": "text", "text": "\n\n"})
					}
					roundText = true
					send(map[string]any{"type": "text", "text": d.Text})
				}
			}
		}
		wroteText = wroteText || roundText
		if err := stream.Err(); err != nil {
			log.Printf("assistant: %v", err)
			send(map[string]any{"type": "error", "error": "Ассистент временно недоступен, попробуйте позже."})
			return
		}
		switch acc.StopReason {
		case anthropic.BetaStopReasonPauseTurn:
			params.Messages = append(params.Messages, acc.ToParam())
			continue
		case anthropic.BetaStopReasonToolUse:
			params.Messages = append(params.Messages, acc.ToParam())
			var results []anthropic.BetaContentBlockParamUnion
			for _, block := range acc.Content {
				tu, ok := block.AsAny().(anthropic.BetaToolUseBlock)
				if !ok {
					continue
				}
				text, isErr, titles := a.runAssistantTool(r.Context(), tu.Name, tu.JSON.Input.Raw(), in.Lang)
				if len(titles) > 0 {
					send(map[string]any{"type": "titles", "titles": titles})
				}
				results = append(results, anthropic.NewBetaToolResultBlock(tu.ID, text, isErr))
			}
			params.Messages = append(params.Messages, anthropic.NewBetaUserMessage(results...))
			continue
		case anthropic.BetaStopReasonRefusal:
			send(map[string]any{"type": "error", "error": "С этим запросом ассистент помочь не может."})
			return
		}
		break
	}
	send(map[string]any{"type": "done"})
}
