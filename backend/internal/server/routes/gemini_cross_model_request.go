package routes

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
)

// 只声明可以完整传给 Chat 的字段。不能使用宽松解码：忽略安全配置、
// 签名或内置工具会把客户端请求变成另一个任务。
type geminiChatRequest struct {
	Contents []geminiChatContent `json:"contents"`
	System   *geminiChatContent  `json:"systemInstruction"`
	Config   struct {
		Temperature *float64 `json:"temperature"`
		TopP        *float64 `json:"topP"`
		MaxTokens   *int     `json:"maxOutputTokens"`
		Candidates  *int     `json:"candidateCount"`
		Modalities  []string `json:"responseModalities"`
		MIME        string   `json:"responseMimeType"`
		Thinking    *struct {
			Level  string `json:"thinkingLevel"`
			Budget *int   `json:"thinkingBudget"`
		} `json:"thinkingConfig"`
	} `json:"generationConfig"`
	Tools []struct {
		Declarations []struct {
			Name        string            `json:"name"`
			Description string            `json:"description"`
			Parameters  *geminiChatSchema `json:"parameters"`
			JSONSchema  *geminiChatSchema `json:"parametersJsonSchema"`
		} `json:"functionDeclarations"`
	} `json:"tools"`
	ToolConfig *struct {
		Calling struct {
			Mode  string   `json:"mode"`
			Names []string `json:"allowedFunctionNames"`
		} `json:"functionCallingConfig"`
	} `json:"toolConfig"`
}

type geminiChatContent struct {
	Role  string `json:"role"`
	Parts []struct {
		Text *string `json:"text"`
		Call *struct {
			ID   string         `json:"id"`
			Name string         `json:"name"`
			Args jsontext.Value `json:"args"`
		} `json:"functionCall"`
		Result *struct {
			ID       string         `json:"id"`
			Name     string         `json:"name"`
			Response jsontext.Value `json:"response"`
		} `json:"functionResponse"`
	} `json:"parts"`
}

type geminiChatSchema struct {
	Type        string                       `json:"type"`
	Description string                       `json:"description,omitempty"`
	Properties  map[string]*geminiChatSchema `json:"properties,omitempty"`
	Required    []string                     `json:"required,omitempty"`
	Items       *geminiChatSchema            `json:"items,omitempty"`
	Enum        []string                     `json:"enum,omitempty"`
	Additional  *bool                        `json:"additionalProperties,omitempty"`
}

var (
	geminiChatName       = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	geminiChatID         = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,256}$`)
	errGeminiChatTools   = errors.New("不支持的函数声明、参数或工具选择")
	errGeminiChatHistory = errors.New("不支持的消息内容或无法唯一匹配的函数调用与结果")
)

// Gemini Schema 的类型枚举通常为大写；只改类型，不能改属性名、枚举值或用户数据。
func (s *geminiChatSchema) normalize() bool {
	if s == nil {
		return false
	}
	s.Type = strings.ToLower(s.Type)
	if s.Type != "object" && (s.Properties != nil || s.Required != nil || s.Additional != nil) ||
		s.Type != "array" && s.Items != nil || s.Type != "string" && s.Enum != nil {
		return false
	}
	switch s.Type {
	case "object":
		for _, child := range s.Properties {
			if child == nil || !child.normalize() {
				return false
			}
		}
		for _, name := range s.Required {
			if s.Properties[name] == nil {
				return false
			}
		}
	case "array":
		return s.Items != nil && s.Items.normalize()
	case "string", "integer", "number", "boolean":
	default:
		return false
	}
	return true
}

func (r *geminiChatRequest) applyTools(out *apicompat.ChatCompletionsRequest) error {
	declared := make(map[string]bool)
	for _, tool := range r.Tools {
		if len(tool.Declarations) == 0 {
			return errGeminiChatTools
		}
		for _, f := range tool.Declarations {
			if !geminiChatName.MatchString(f.Name) || declared[f.Name] || f.Parameters != nil && f.JSONSchema != nil {
				return errGeminiChatTools
			}
			declared[f.Name] = true
			schema := f.Parameters
			if schema == nil {
				schema = f.JSONSchema
			}
			params := []byte(`{"type":"object","properties":{}}`)
			if schema != nil {
				if !schema.normalize() || schema.Type != "object" {
					return errGeminiChatTools
				}
				params, _ = json.Marshal(schema)
			}
			out.Tools = append(out.Tools, apicompat.ChatTool{Type: "function", Function: &apicompat.ChatFunction{Name: f.Name, Description: f.Description, Parameters: params}})
		}
	}
	if r.ToolConfig == nil {
		return nil
	}
	choice := r.ToolConfig.Calling
	if len(declared) == 0 || len(choice.Names) > 0 && choice.Mode != "ANY" {
		return errGeminiChatTools
	}
	switch choice.Mode {
	case "", "AUTO":
		out.ToolChoice = json.RawMessage(`"auto"`)
	case "NONE":
		out.ToolChoice = json.RawMessage(`"none"`)
	case "ANY":
		out.ToolChoice = json.RawMessage(`"required"`)
		if len(choice.Names) > 0 {
			if len(choice.Names) != 1 || !declared[choice.Names[0]] {
				return errGeminiChatTools
			}
			out.ToolChoice, _ = json.Marshal(map[string]any{"type": "function", "function": map[string]string{"name": choice.Names[0]}})
		}
	default:
		return errGeminiChatTools
	}
	return nil
}

func (r *geminiChatRequest) applyMessages(out *apicompat.ChatCompletionsRequest) error {
	if len(r.Contents) == 0 {
		return errGeminiChatHistory
	}
	turns := r.Contents
	if r.System != nil {
		if r.System.Role != "" && r.System.Role != "system" && r.System.Role != "user" {
			return errGeminiChatHistory
		}
		turns = append([]geminiChatContent{{Role: "system", Parts: r.System.Parts}}, turns...)
	}
	used := make(map[string]bool)
	pending := make(map[string]string)
	for i, turn := range turns {
		role := turn.Role
		switch role {
		case "", "user", "function":
			role = "user"
		case "model":
			role = "assistant"
		case "system":
			if i != 0 || r.System == nil {
				return errGeminiChatHistory
			}
		default:
			return errGeminiChatHistory
		}
		if len(turn.Parts) == 0 {
			return errGeminiChatHistory
		}
		var text strings.Builder
		msg := apicompat.ChatMessage{Role: role}
		for j, p := range turn.Parts {
			switch {
			case p.Result != nil:
				if role != "user" || p.Text != nil || p.Call != nil || p.Result.Response.Kind() != '{' {
					return errGeminiChatHistory
				}
				id := p.Result.ID
				if id == "" {
					// 同名并行调用必须提供 ID，不猜测结果顺序。
					for candidate, name := range pending {
						if name == p.Result.Name {
							if id != "" {
								return errGeminiChatHistory
							}
							id = candidate
						}
					}
				}
				if id == "" || p.Result.Name == "" || pending[id] != p.Result.Name {
					return errGeminiChatHistory
				}
				delete(pending, id)
				content, _ := json.Marshal(string(p.Result.Response))
				out.Messages = append(out.Messages, apicompat.ChatMessage{Role: "tool", ToolCallID: id, Content: content})
			case p.Call != nil:
				f := *p.Call
				if role != "assistant" || p.Text != nil || len(pending) != len(msg.ToolCalls) || !geminiChatName.MatchString(f.Name) {
					return errGeminiChatHistory
				}
				if f.ID == "" {
					// 与入口预检共用原始 contents 坐标，systemInstruction 不占调用序号。
					f.ID = fmt.Sprintf("call_gemini_%d_%d", i-(len(turns)-len(r.Contents)), j)
				}
				if used[f.ID] || !geminiChatID.MatchString(f.ID) {
					return errGeminiChatHistory
				}
				if len(f.Args) == 0 {
					f.Args = jsontext.Value(`{}`)
				}
				if f.Args.Kind() != '{' {
					return errGeminiChatHistory
				}
				used[f.ID], pending[f.ID] = true, f.Name
				msg.ToolCalls = append(msg.ToolCalls, apicompat.ChatToolCall{ID: f.ID, Type: "function", Function: apicompat.ChatFunctionCall{Name: f.Name, Arguments: string(f.Args)}})
			case p.Text != nil && turn.Role != "function" && len(pending) == 0:
				text.WriteString(*p.Text)
			default:
				return errGeminiChatHistory
			}
		}
		if text.Len() != 0 {
			msg.Content, _ = json.Marshal(text.String())
		}
		if text.Len() != 0 || len(msg.ToolCalls) != 0 {
			out.Messages = append(out.Messages, msg)
		} else if turn.Parts[0].Result == nil {
			return errGeminiChatHistory
		}
	}
	if len(pending) != 0 {
		return errGeminiChatHistory
	}
	return nil
}

func geminiNativeRequestToChat(body []byte, model string, stream bool, minOutput int) (*apicompat.ChatCompletionsRequest, error) {
	var r geminiChatRequest
	if err := jsonv2.Unmarshal(requestmodel.TrimUTF8BOM(body), &r, jsonv2.RejectUnknownMembers(true)); err != nil {
		if se, ok := errors.AsType[*jsonv2.SemanticError](err); ok && se.Err == jsonv2.ErrUnknownName {
			name := se.JSONPointer.LastToken()
			if geminiChatName.MatchString(name) {
				return nil, fmt.Errorf("跨平台不支持 Gemini 字段 %s", name)
			}
		}
		return nil, errors.New("无效或重复的 Gemini 请求字段")
	}
	g := r.Config
	if g.Candidates != nil && *g.Candidates != 1 || g.MIME != "" && g.MIME != "text/plain" ||
		g.Modalities != nil && (len(g.Modalities) != 1 || g.Modalities[0] != "TEXT") {
		return nil, errors.New("跨平台仅支持单候选纯文本输出")
	}
	if minOutput < 16 {
		minOutput = apicompat.DefaultMinMaxOutputTokens
	}
	if g.MaxTokens != nil && *g.MaxTokens < minOutput {
		return nil, fmt.Errorf("跨平台 maxOutputTokens 不能小于 %d", minOutput)
	}
	out := &apicompat.ChatCompletionsRequest{Model: model, Stream: stream, Temperature: g.Temperature, TopP: g.TopP, MaxCompletionTokens: g.MaxTokens}
	if thinking := g.Thinking; thinking != nil {
		effort := strings.ToLower(thinking.Level)
		if b := thinking.Budget; b != nil {
			// 沿用 Gemini 兼容层的思考档位边界，0 单独保留关闭语义。
			switch {
			case effort != "" || *b < -1:
				return nil, errors.New("无效的 Gemini 思考配置")
			case *b == -1 || *b > 8192:
				effort = "high"
			case *b == 0:
				effort = "none"
			case *b <= 1024:
				effort = "low"
			default:
				effort = "medium"
			}
		}
		switch effort {
		case "", "none", "minimal", "low", "medium", "high", "xhigh":
			out.ReasoningEffort = effort
		default:
			return nil, errors.New("不支持的 Gemini 思考档位")
		}
	}
	if stream {
		out.StreamOptions = &apicompat.ChatStreamOptions{IncludeUsage: true}
	}
	if g.Temperature != nil || g.TopP != nil {
		// 用既有桥判断采样参数是否会被目标型号过滤，不维护第二份推理型号表。
		probe, err := apicompat.ChatCompletionsToResponses(out)
		if err != nil || probe.Temperature != g.Temperature || probe.TopP != g.TopP ||
			g.Temperature != nil && (*g.Temperature < 0 || *g.Temperature > 2) || g.TopP != nil && (*g.TopP < 0 || *g.TopP > 1) {
			return nil, errors.New("目标型号不支持所请求的采样参数")
		}
	}
	if err := r.applyTools(out); err != nil {
		return nil, err
	}
	if err := r.applyMessages(out); err != nil {
		return nil, err
	}
	return out, nil
}
