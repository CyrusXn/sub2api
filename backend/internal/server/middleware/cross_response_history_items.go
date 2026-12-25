package middleware

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"regexp"
	"slices"
	"strings"
)

// 只保留跨账号可独立解释的字段。禁止将原始输出对象、加密推理、托管工具、
// 文件引用等直接转发到另一上游；不能完整解释某一项时放弃整条链。
type crossHistoryItem struct {
	Type      string `json:"type"`
	Role      string `json:"role,omitempty"`
	Content   string `json:"content,omitempty"`
	Phase     string `json:"phase,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	// 空字符串也是已返回的工具结果，只有 nil 才能省略。
	Output      *string `json:"output,omitzero"`
	wireID      string  // 仅在写出时用于核对 SSE 事件，不进入缓存或回放请求。
	placeholder bool
}

var crossCallID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,256}$`)

func crossItems(raw jsontext.Value, output bool) []crossHistoryItem {
	if !output && raw.Kind() == '"' {
		var text string
		if json.Unmarshal(raw, &text) != nil || text == "" {
			return nil
		}
		return []crossHistoryItem{{Type: "message", Role: "user", Content: text}}
	}
	if raw.Kind() != '[' {
		return nil
	}
	// 逐项解析，避免大量极小的数组元素在检查条数前膨胀为对象切片。
	d := jsontext.NewDecoder(bytes.NewBuffer(raw))
	if _, err := d.ReadToken(); err != nil {
		return nil
	}
	var items []crossHistoryItem
	for d.PeekKind() != ']' {
		var f crossFields
		if len(items) == crossHistoryMaxItems || json.UnmarshalDecode(d, &f) != nil {
			return nil
		}
		item, ok := crossItem(f, output)
		if !ok {
			return nil
		}
		if output {
			item.wireID = f.text("id")
		}
		items = append(items, item)
	}
	return items
}

func (f crossFields) only(names ...string) bool {
	for name := range f {
		if !slices.Contains(names, name) {
			return false
		}
	}
	return true
}

func crossItem(f crossFields, output bool) (crossHistoryItem, bool) {
	item := crossHistoryItem{Type: f.text("type")}
	if f["status"] != nil && f.text("status") != "completed" {
		return item, false
	}
	if !output && f["type"] == nil {
		item.Type = "message"
	}
	switch item.Type {
	case "message":
		if !f.only("type", "role", "content", "phase", "id", "status") {
			return item, false
		}
		item.Role = f.text("role")
		switch item.Role {
		case "assistant":
			item.Phase = f.text("phase")
			if f["phase"] != nil && f["phase"].Kind() != 'n' && item.Phase != "commentary" && item.Phase != "final_answer" {
				return item, false
			}
		case "user", "developer", "system":
			if output || f["phase"] != nil || f["id"] != nil {
				return item, false
			}
		default:
			return item, false
		}
		item.Content = crossMessageText(f, item.Role == "assistant")
		if item.Role == "assistant" && strings.TrimSpace(item.Content) == "" {
			item.placeholder = item.Content == " " && item.Phase == "" && f.text("status") == "completed" &&
				strings.HasPrefix(f.text("id"), "msg_") && f["content"].Kind() == '['
			return item, item.placeholder
		}
		return item, item.Content != ""
	case "function_call":
		if !f.only("type", "call_id", "name", "arguments", "id", "status") {
			return item, false
		}
		item.CallID, item.Name, item.Arguments = f.text("call_id"), f.text("name"), f.text("arguments")
		args := jsontext.Value(item.Arguments)
		return item, crossCallID.MatchString(item.CallID) && crossCallID.MatchString(item.Name) && args.Kind() == '{' && args.IsValid()
	case "function_call_output":
		if output || !f.only("type", "call_id", "output", "id", "status") || f["output"].Kind() != '"' {
			return item, false
		}
		item.CallID = f.text("call_id")
		value := f.text("output")
		item.Output = &value
		return item, crossCallID.MatchString(item.CallID)
	}
	return item, false
}

func crossMessageText(f crossFields, assistant bool) string {
	if f["content"].Kind() == '"' {
		return f.text("content")
	}
	var parts []crossFields
	if json.Unmarshal(f["content"], &parts) != nil || len(parts) != 1 {
		return ""
	}
	p := parts[0]
	if !p.only("type", "text", "annotations", "logprobs") ||
		(p.text("type") != "input_text" && (!assistant || p.text("type") != "output_text")) {
		return ""
	}
	for _, name := range []string{"annotations", "logprobs"} {
		if v := p[name]; v != nil && v.Kind() != 'n' && string(v) != "[]" {
			return ""
		}
	}
	return p.text("text")
}

// 客户端可能同时重发完整历史或最后一组调用。只合并精确重叠的边界，
// 不按文本全局去重（用户可以有意重复同一问题）。
func mergeCrossItems(history, current []crossHistoryItem) []crossHistoryItem {
	// 全量重发可能包含网关插入的独立空格。只允许它出现在已核对的历史前缀内。
	lastPlaceholder := -1
	filtered := current[:0]
	for _, item := range current {
		if item.placeholder {
			lastPlaceholder = len(filtered)
			continue
		}
		filtered = append(filtered, item)
	}
	current = filtered
	for n := min(len(history), len(current)); n > 0; n-- {
		if n <= lastPlaceholder {
			return nil
		}
		if slices.EqualFunc(history[len(history)-n:], current[:n], func(a, b crossHistoryItem) bool {
			if a.Output != nil && b.Output != nil && *a.Output == *b.Output {
				a.Output, b.Output = nil, nil
			}
			return a == b
		}) {
			return append(history, current[n:]...)
		}
	}
	if lastPlaceholder >= 0 {
		return nil
	}
	return append(history, current...)
}

// 只有响应末尾允许尚未返回结果的调用。发给下一模型前必须一一闭合，
// 包括并行调用；历史 call_id 也不能被重新使用。
func crossToolsValid(items []crossHistoryItem, allowPending bool) bool {
	calls := make(map[string]bool)
	pending := 0
	for _, item := range items {
		switch item.Type {
		case "function_call":
			if _, seen := calls[item.CallID]; seen {
				return false
			}
			calls[item.CallID] = true
			pending++
		case "function_call_output":
			if !calls[item.CallID] {
				return false
			}
			calls[item.CallID] = false
			pending--
		case "message":
			if pending != 0 {
				return false
			}
		}
	}
	return allowPending || pending == 0
}
