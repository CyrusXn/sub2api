package routes

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
)

const geminiChatBufferLimit = 8 << 20

var errGeminiChatResponse = errors.New("Chat 响应不完整或包含无法转换的内容")

// message 和 delta 共用同一套文本/函数校验。允许供应商附加顶层元数据，
// 但不能把音频、旧式 function_call 或其他未知消息内容当作空文本。
type geminiChatEnvelope struct {
	ID      string               `json:"id"`
	Model   string               `json:"model"`
	Usage   *apicompat.ChatUsage `json:"usage"`
	Choices []struct {
		Index   int            `json:"index"`
		Message jsontext.Value `json:"message"`
		Delta   jsontext.Value `json:"delta"`
		Finish  string         `json:"finish_reason"`
	} `json:"choices"`
}

type geminiChatDelta struct {
	Role        string                   `json:"role"`
	Content     string                   `json:"content"`
	Reasoning   string                   `json:"reasoning"`
	Thinking    string                   `json:"reasoning_content"`
	Refusal     string                   `json:"refusal"`
	Annotations []jsontext.Value         `json:"annotations"`
	Calls       []apicompat.ChatToolCall `json:"tool_calls"`
}

type geminiCallDelta struct {
	id         string
	name, args strings.Builder
}

type geminiChatOutput struct {
	request           *apicompat.ChatCompletionsRequest
	id, model, finish string
	usage             *antigravity.GeminiUsageMetadata
	calls             map[int]*geminiCallDelta
	callBytes         int
	refused           bool
}

func geminiChatUsage(u *apicompat.ChatUsage) *antigravity.GeminiUsageMetadata {
	usage := &antigravity.GeminiUsageMetadata{PromptTokenCount: u.PromptTokens, CandidatesTokenCount: u.CompletionTokens, TotalTokenCount: u.TotalTokens}
	if usage.TotalTokenCount == 0 {
		usage.TotalTokenCount = u.PromptTokens + u.CompletionTokens
	}
	if d := u.PromptTokensDetails; d != nil {
		usage.CachedContentTokenCount = d.CachedTokens
	}
	if d := u.CompletionTokensDetails; d != nil {
		// Chat 的输出已包含推理，Gemini 的候选与思考分别计数。
		usage.ThoughtsTokenCount = d.ReasoningTokens
		usage.CandidatesTokenCount = max(0, u.CompletionTokens-d.ReasoningTokens)
	}
	return usage
}

func (s *geminiChatOutput) addCalls(calls []apicompat.ChatToolCall) error {
	for i, call := range calls {
		idx := i
		if call.Index != nil {
			idx = *call.Index
		} else if s.request.Stream {
			return errGeminiChatResponse
		}
		if idx < 0 || idx >= 128 || call.Type != "" && call.Type != "function" {
			return errGeminiChatResponse
		}
		if s.calls == nil {
			s.calls = make(map[int]*geminiCallDelta)
		}
		c := s.calls[idx]
		if c == nil {
			c = new(geminiCallDelta)
			s.calls[idx] = c
		} else if !s.request.Stream {
			return errGeminiChatResponse
		}
		if call.ID != "" {
			if !geminiChatID.MatchString(call.ID) || c.id != "" && c.id != call.ID {
				return errGeminiChatResponse
			}
			c.id = call.ID
		}
		name := call.Function.Name
		if name != "" {
			if c.name.Len() != 0 && c.name.String() != name {
				return errGeminiChatResponse
			}
			if c.name.Len() == 0 {
				c.name.WriteString(name)
			}
		}
		args := call.Function.Arguments
		s.callBytes += len(args) + len(name)
		if s.callBytes > geminiChatBufferLimit {
			return errGeminiChatResponse
		}
		c.args.WriteString(args)
	}
	return nil
}

func (s *geminiChatOutput) accept(raw []byte) ([]antigravity.GeminiPart, error) {
	var in geminiChatEnvelope
	if jsonv2.Unmarshal(raw, &in) != nil || len(in.Choices) > 1 {
		return nil, errGeminiChatResponse
	}
	if in.ID != "" {
		s.id = in.ID
	}
	if in.Model != "" {
		s.model = in.Model
	}
	if in.Usage != nil {
		s.usage = geminiChatUsage(in.Usage)
	}
	if len(in.Choices) == 0 && in.Usage != nil && s.request.Stream {
		return nil, nil
	}
	if len(in.Choices) == 0 || in.Choices[0].Index != 0 || s.finish != "" {
		return nil, errGeminiChatResponse
	}
	choice := in.Choices[0]
	payload, other := choice.Message, choice.Delta
	if s.request.Stream {
		payload, other = other, payload
	}
	if len(other) != 0 || payload.Kind() != '{' && !(s.request.Stream && choice.Finish != "" && (len(payload) == 0 || payload.Kind() == 'n')) {
		return nil, errGeminiChatResponse
	}
	var d geminiChatDelta
	if payload.Kind() == '{' && jsonv2.Unmarshal(payload, &d, jsonv2.RejectUnknownMembers(true)) != nil {
		return nil, errGeminiChatResponse
	}
	if d.Role != "" && d.Role != "assistant" || len(d.Annotations) != 0 || d.Thinking != "" && d.Reasoning != "" {
		return nil, errGeminiChatResponse
	}
	var parts []antigravity.GeminiPart
	if thought := d.Thinking + d.Reasoning; thought != "" {
		parts = append(parts, antigravity.GeminiPart{Text: thought, Thought: true})
	}
	if d.Content != "" {
		parts = append(parts, antigravity.GeminiPart{Text: d.Content})
	}
	if d.Refusal != "" {
		s.refused = true
		parts = append(parts, antigravity.GeminiPart{Text: d.Refusal})
	}
	if err := s.addCalls(d.Calls); err != nil {
		return nil, err
	}
	s.finish = choice.Finish
	return parts, nil
}

func (s *geminiChatOutput) response(parts []antigravity.GeminiPart, final bool) ([]byte, error) {
	if s.model == "" {
		s.model = s.request.Model
	}
	out := antigravity.GeminiResponse{ResponseID: s.id, ModelVersion: s.model}
	var candidate antigravity.GeminiCandidate
	if final {
		switch s.finish {
		case "tool_calls":
			if len(s.calls) == 0 {
				return nil, errGeminiChatResponse
			}
			fallthrough
		case "stop":
			candidate.FinishReason = "STOP"
		case "length":
			candidate.FinishReason = "MAX_TOKENS"
		case "content_filter":
			candidate.FinishReason = "SAFETY"
		default:
			return nil, errGeminiChatResponse
		}
		if s.refused {
			candidate.FinishReason = "SAFETY"
		}
		if len(s.calls) != 0 {
			if candidate.FinishReason != "STOP" {
				return nil, errGeminiChatResponse
			}
			calls, err := s.functionParts()
			if err != nil {
				return nil, err
			}
			parts = append(parts, calls...)
		}
		out.UsageMetadata = s.usage
	}
	if len(parts) > 0 {
		candidate.Content = &antigravity.GeminiContent{Role: "model", Parts: parts}
	}
	out.Candidates = []antigravity.GeminiCandidate{candidate}
	return json.Marshal(out)
}

func (s *geminiChatOutput) functionParts() ([]antigravity.GeminiPart, error) {
	var parts []antigravity.GeminiPart
	allowed := make(map[string]bool)
	for _, tool := range s.request.Tools {
		allowed[tool.Function.Name] = true
	}
	var choice apicompat.ChatTool
	if string(s.request.ToolChoice) == `"none"` {
		return nil, errGeminiChatResponse
	}
	if len(s.request.ToolChoice) > 0 && s.request.ToolChoice[0] == '{' {
		if json.Unmarshal(s.request.ToolChoice, &choice) != nil || choice.Function == nil {
			return nil, errGeminiChatResponse
		}
	}
	seen := make(map[string]bool)
	for _, message := range s.request.Messages {
		for _, call := range message.ToolCalls {
			if call.ID != "" {
				seen[call.ID] = true
			}
		}
	}
	indices := make([]int, 0, len(s.calls))
	for idx := range s.calls {
		indices = append(indices, idx)
	}
	slices.Sort(indices)
	for _, idx := range indices {
		c := s.calls[idx]
		if c == nil || !allowed[c.name.String()] || choice.Function != nil && choice.Function.Name != c.name.String() || seen[c.id] {
			return nil, errGeminiChatResponse
		}
		if c.id != "" {
			seen[c.id] = true
		}
		args := jsontext.Value(c.args.String())
		if args.Kind() != '{' || !args.IsValid() {
			return nil, errGeminiChatResponse
		}
		parts = append(parts, antigravity.GeminiPart{FunctionCall: &antigravity.GeminiFunctionCall{ID: c.id, Name: c.name.String(), Args: json.RawMessage(args)}})
	}
	return parts, nil
}
