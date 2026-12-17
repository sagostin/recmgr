// Package llm contains LLM adapters used to draft greeting scripts.
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

type Request struct {
	System string
	Prompt string
	Schema json.RawMessage // JSON schema the reply must match
	// OnEvent, if set, makes the call stream and receives progress as it arrives.
	OnEvent func(Event)
}

// Event is a piece of a streaming reply.
type Event struct {
	Kind string `json:"type"` // "thinking" or "text"
	Text string `json:"text"`
}

func (r Request) emit(kind, text string) {
	if r.OnEvent != nil && text != "" {
		r.OnEvent(Event{Kind: kind, Text: text})
	}
}

type Adapter interface {
	// GenerateJSON returns a JSON document matching Request.Schema.
	GenerateJSON(ctx context.Context, r Request) ([]byte, error)
}

type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	Options map[string]string
}

type Field struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder,omitempty"`
	Help        string `json:"help,omitempty"`
}

type Type struct {
	ID             string  `json:"id"`
	Label          string  `json:"label"`
	Description    string  `json:"description"`
	NeedsKey       bool    `json:"needs_key"`
	DefaultBaseURL string  `json:"default_base_url"`
	DefaultModel   string  `json:"default_model"`
	Options        []Field `json:"options"`
	new            func(Config) Adapter
}

var Types = []Type{
	{
		ID: "anthropic", Label: "Anthropic (Claude)", NeedsKey: true,
		Description:  "Claude via the Anthropic API.",
		DefaultModel: "claude-opus-5-5",
		Options:      []Field{{Key: "effort", Label: "Effort", Placeholder: "medium", Help: "low, medium, high"}},
		new:          func(c Config) Adapter { return &claude{c} },
	},
	{
		ID: "openai", Label: "OpenAI-compatible chat",
		Description:    "Any /chat/completions endpoint: OpenAI, Azure OpenAI, OpenRouter, Groq, Ollama, LM Studio, vLLM…",
		DefaultBaseURL: "https://api.openai.com/v1", DefaultModel: "gpt-4.1-mini",
		Options: []Field{
			{Key: "json_mode", Label: "JSON mode", Placeholder: "schema", Help: "schema, object or none, depending on what the server supports."},
			{Key: "auth_header", Label: "Auth header", Placeholder: "Authorization", Help: "Use api-key for Azure OpenAI."},
		},
		new: func(c Config) Adapter { return &openAIChat{c} },
	},
	{
		ID: "anthropic_compat", Label: "Anthropic-compatible messages",
		Description:    "Any Anthropic-style /v1/messages endpoint: gateways such as Bifrost or LiteLLM, Kimi, MiniMax, DeepSeek, OpenRouter…",
		DefaultBaseURL: "https://api.anthropic.com", DefaultModel: "claude-sonnet-5-5",
		Options: []Field{
			{Key: "json_mode", Label: "JSON mode", Placeholder: "prompt", Help: "prompt (instructions only) or schema (send output_config.format, if the server supports structured output)."},
			{Key: "auth_header", Label: "Auth header", Placeholder: "x-api-key", Help: "x-api-key, Authorization (Bearer) or any other header name."},
			{Key: "max_tokens", Label: "Max tokens", Placeholder: "8000"},
		},
		new: func(c Config) Adapter { return &anthropicCompat{c} },
	},
}

func TypeByID(id string) (Type, bool) {
	for _, t := range Types {
		if t.ID == id {
			return t, true
		}
	}
	return Type{}, false
}

func New(typ string, c Config) (Adapter, error) {
	t, ok := TypeByID(typ)
	if !ok {
		return nil, fmt.Errorf("unknown LLM type %q", typ)
	}
	if c.BaseURL == "" {
		c.BaseURL = t.DefaultBaseURL
	}
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
	if c.Model == "" {
		c.Model = t.DefaultModel
	}
	if c.Options == nil {
		c.Options = map[string]string{}
	}
	if t.NeedsKey && c.APIKey == "" {
		return nil, fmt.Errorf("%s needs an API key", t.Label)
	}
	return t.new(c), nil
}

// ---- Anthropic -------------------------------------------------------------------

type claude struct{ c Config }

func (p *claude) GenerateJSON(ctx context.Context, r Request) ([]byte, error) {
	opts := []option.RequestOption{option.WithAPIKey(p.c.APIKey)}
	if p.c.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(p.c.BaseURL))
	}
	client := anthropic.NewClient(opts...)

	effort := anthropic.BetaOutputConfigEffort(p.c.Options["effort"])
	if effort == "" {
		effort = anthropic.BetaOutputConfigEffortMedium
	}
	params := anthropic.BetaMessageNewParams{
		Model:     p.c.Model,
		MaxTokens: 16000,
		System:    []anthropic.BetaTextBlockParam{{Text: r.System}},
		Messages: []anthropic.BetaMessageParam{
			anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(r.Prompt)),
		},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: effort,
			Format: anthropic.BetaJSONOutputFormatParam{Schema: r.Schema},
		},
		// Re-serve policy declines on a fallback model inside the same call.
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
	}
	var resp *anthropic.BetaMessage
	var err error
	if r.OnEvent == nil {
		resp, err = client.Beta.Messages.New(ctx, params)
	} else {
		resp = &anthropic.BetaMessage{}
		stream := client.Beta.Messages.NewStreaming(ctx, params)
		for stream.Next() {
			ev := stream.Current()
			if err = resp.Accumulate(ev); err != nil {
				break
			}
			if d, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); ok {
				switch dd := d.Delta.AsAny().(type) {
				case anthropic.BetaTextDelta:
					r.emit("text", dd.Text)
				case anthropic.BetaThinkingDelta:
					r.emit("thinking", dd.Thinking)
				}
			}
		}
		if err == nil {
			err = stream.Err()
		}
		stream.Close()
	}
	if err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			return nil, fmt.Errorf("anthropic API %d: %s", apiErr.StatusCode, apiErr.Error())
		}
		return nil, err
	}
	if resp.StopReason == anthropic.BetaStopReasonRefusal {
		return nil, errors.New("the model declined this request")
	}
	if resp.StopReason == anthropic.BetaStopReasonMaxTokens {
		return nil, errors.New("the reply was cut off (max tokens)")
	}
	var out strings.Builder
	for _, block := range resp.Content {
		if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			out.WriteString(t.Text)
		}
	}
	return []byte(out.String()), nil
}

// ---- OpenAI-compatible chat ----------------------------------------------------------

type openAIChat struct{ c Config }

// Callers bound each call with their context; this is only a backstop.
var httpClient = &http.Client{Timeout: 20 * time.Minute}

func (p *openAIChat) GenerateJSON(ctx context.Context, r Request) ([]byte, error) {
	body := map[string]any{
		"model": p.c.Model,
		"messages": []map[string]string{
			{"role": "system", "content": r.System},
			{"role": "user", "content": r.Prompt + "\n\nReply with a single JSON object matching this JSON schema, and nothing else:\n" + string(r.Schema)},
		},
	}
	if r.OnEvent != nil {
		body["stream"] = true
	}
	switch p.c.Options["json_mode"] {
	case "none":
	case "object":
		body["response_format"] = map[string]string{"type": "json_object"}
	default:
		body["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "result", "schema": r.Schema, "strict": true}}
	}
	b, _ := json.Marshal(body)
	url := p.c.BaseURL + "/chat/completions"
	if i := strings.Index(p.c.BaseURL, "?"); i >= 0 {
		url = p.c.BaseURL[:i] + "/chat/completions" + p.c.BaseURL[i:]
	}
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.c.APIKey != "" {
		if h := p.c.Options["auth_header"]; h != "" && !strings.EqualFold(h, "authorization") {
			req.Header.Set(h, p.c.APIKey)
		} else {
			req.Header.Set("Authorization", "Bearer "+p.c.APIKey)
		}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, httpError(req.URL.Host, resp.StatusCode, data, p.c.Model)
	}
	if r.OnEvent != nil && isEventStream(resp) {
		var text strings.Builder
		var refusal, finish string
		err := readSSE(resp.Body, func(_, data string) error {
			var c struct {
				Choices []struct {
					Delta struct {
						Content          string `json:"content"`
						Refusal          string `json:"refusal"`
						ReasoningContent string `json:"reasoning_content"`
						Reasoning        string `json:"reasoning"`
					} `json:"delta"`
					FinishReason string `json:"finish_reason"`
				} `json:"choices"`
				Error json.RawMessage `json:"error"`
			}
			if err := json.Unmarshal([]byte(data), &c); err != nil {
				return nil // skip keep-alives and anything unexpected
			}
			if len(c.Error) > 0 && string(c.Error) != "null" {
				return httpError(req.URL.Host, resp.StatusCode, []byte(data), p.c.Model)
			}
			for _, ch := range c.Choices {
				r.emit("thinking", ch.Delta.ReasoningContent+ch.Delta.Reasoning)
				r.emit("text", ch.Delta.Content)
				text.WriteString(ch.Delta.Content)
				refusal += ch.Delta.Refusal
				if ch.FinishReason != "" {
					finish = ch.FinishReason
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if refusal != "" {
			return nil, errors.New("the model declined: " + refusal)
		}
		if finish == "length" {
			return nil, errors.New("the reply was cut off (max tokens)")
		}
		if text.Len() == 0 {
			return nil, errors.New("empty reply")
		}
		return []byte(ExtractJSON(text.String())), nil
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
				Refusal string `json:"refusal"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	if len(out.Choices) == 0 {
		return nil, errors.New("empty reply")
	}
	if out.Choices[0].Message.Refusal != "" {
		return nil, errors.New("the model declined: " + out.Choices[0].Message.Refusal)
	}
	return []byte(ExtractJSON(out.Choices[0].Message.Content)), nil
}

// ---- Anthropic-compatible messages -------------------------------------------------

// anthropicCompat speaks the plain Messages API over HTTP, with no beta features,
// so that third-party servers and gateways that mimic it accept the request.
type anthropicCompat struct{ c Config }

func (p *anthropicCompat) GenerateJSON(ctx context.Context, r Request) ([]byte, error) {
	maxTokens := 8000
	if v, err := strconv.Atoi(p.c.Options["max_tokens"]); err == nil && v > 0 {
		maxTokens = v
	}
	body := map[string]any{
		"model":      p.c.Model,
		"max_tokens": maxTokens,
		"system":     r.System,
		"messages": []map[string]string{
			{"role": "user", "content": r.Prompt + "\n\nReply with a single JSON object matching this JSON schema, and nothing else:\n" + string(r.Schema)},
		},
	}
	if r.OnEvent != nil {
		body["stream"] = true
	}
	if p.c.Options["json_mode"] == "schema" {
		body["output_config"] = map[string]any{"format": map[string]any{"type": "json_schema", "schema": r.Schema}}
	}
	b, _ := json.Marshal(body)

	// Accept a base URL given with or without /v1 (e.g. https://gw/anthropic or https://gw/anthropic/v1).
	base, query := p.c.BaseURL, ""
	if i := strings.Index(base, "?"); i >= 0 {
		base, query = base[:i], base[i:]
	}
	base = strings.TrimRight(base, "/")
	path := "/v1/messages"
	if strings.HasSuffix(base, "/v1") {
		path = "/messages"
	}
	req, err := http.NewRequestWithContext(ctx, "POST", base+path+query, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	if p.c.APIKey != "" {
		switch h := p.c.Options["auth_header"]; {
		case h == "" || strings.EqualFold(h, "x-api-key"):
			req.Header.Set("x-api-key", p.c.APIKey)
		case strings.EqualFold(h, "authorization"):
			req.Header.Set("Authorization", "Bearer "+p.c.APIKey)
		default:
			req.Header.Set(h, p.c.APIKey)
		}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, httpError(req.URL.Host, resp.StatusCode, data, p.c.Model)
	}
	if r.OnEvent != nil && isEventStream(resp) {
		var text strings.Builder
		var stop string
		err := readSSE(resp.Body, func(_, data string) error {
			var e struct {
				Type  string `json:"type"`
				Delta struct {
					Type       string `json:"type"`
					Text       string `json:"text"`
					Thinking   string `json:"thinking"`
					StopReason string `json:"stop_reason"`
				} `json:"delta"`
			}
			if err := json.Unmarshal([]byte(data), &e); err != nil {
				return nil
			}
			switch e.Type {
			case "error":
				return httpError(req.URL.Host, resp.StatusCode, []byte(data), p.c.Model)
			case "content_block_delta":
				switch e.Delta.Type {
				case "text_delta":
					r.emit("text", e.Delta.Text)
					text.WriteString(e.Delta.Text)
				case "thinking_delta":
					r.emit("thinking", e.Delta.Thinking)
				}
			case "message_delta":
				if e.Delta.StopReason != "" {
					stop = e.Delta.StopReason
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		switch stop {
		case "refusal":
			return nil, errors.New("the model declined this request")
		case "max_tokens":
			return nil, errors.New("the reply was cut off (max tokens)")
		}
		if text.Len() == 0 {
			return nil, errors.New("empty reply")
		}
		return []byte(ExtractJSON(text.String())), nil
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	var out struct {
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	switch out.StopReason {
	case "refusal":
		return nil, errors.New("the model declined this request")
	case "max_tokens":
		return nil, errors.New("the reply was cut off (max tokens)")
	}
	var text strings.Builder
	for _, c := range out.Content {
		if c.Type == "text" {
			text.WriteString(c.Text)
		}
	}
	if text.Len() == 0 {
		return nil, errors.New("empty reply")
	}
	return []byte(ExtractJSON(text.String())), nil
}

func isEventStream(resp *http.Response) bool {
	return strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream")
}

// readSSE calls fn for each server-sent event until the stream ends or sends [DONE].
func readSSE(body io.Reader, fn func(event, data string) error) error {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	var event string
	var data []string
	flush := func() error {
		defer func() { event, data = "", nil }()
		if len(data) == 0 {
			return nil
		}
		d := strings.Join(data, "\n")
		if d == "[DONE]" {
			return io.EOF
		}
		return fn(event, d)
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if err := flush(); err != nil {
				if err == io.EOF {
					return nil
				}
				return err
			}
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[6:])
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(line[5:], " "))
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if err := flush(); err != nil && err != io.EOF {
		return err
	}
	return nil
}

// httpError turns an error response into a readable message, pulling out the
// error message from the usual {"error":{"message":...}} / {"message":...} shapes.
func httpError(host string, status int, data []byte, model string) error {
	var e struct {
		Type    string          `json:"type"`
		Message string          `json:"message"`
		Error   json.RawMessage `json:"error"`
	}
	msg := ""
	if json.Unmarshal(data, &e) == nil {
		var inner struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		var str string
		switch {
		case json.Unmarshal(e.Error, &inner) == nil && inner.Message != "":
			msg = inner.Message
			if e.Type == "" {
				e.Type = inner.Type
			}
		case json.Unmarshal(e.Error, &str) == nil && str != "":
			msg = str
		case e.Message != "":
			msg = e.Message
		}
		if msg != "" && e.Type != "" && e.Type != "error" {
			msg = e.Type + ": " + msg
		}
	}
	if msg == "" {
		msg = string(data)
		if len(msg) > 400 {
			msg = msg[:400]
		}
	}
	return fmt.Errorf("%s returned %d: %s (model sent: %q)", host, status, msg, model)
}

// ExtractJSON pulls the outermost {...} from a reply that may carry prose or code fences.
func ExtractJSON(s string) string {
	start, end := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}
