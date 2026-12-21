package service

import (
	"encoding/json"
	"hash/maphash"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

// 限制保留量与解析开销。对无法完整分析的字段只记长度和轮内指纹，绝不截取原始 JSON。
const diagnosticScanLimit = 4 << 20

type diagnosticSnapshot struct {
	History    *diagnosticHistory `json:"history,omitempty"`
	Bytes      int                `json:"bytes"`
	Digest     string             `json:"digest"`
	Model      string             `json:"model,omitempty"`
	Context    int                `json:"context"`
	Tools      int                `json:"tool_count"`
	Roles      map[string]int     `json:"roles,omitempty"`
	Types      map[string]int     `json:"item_types,omitempty"`
	Encrypted  int                `json:"encrypted_count"`
	References int                `json:"reference_count"`
	Body       json.RawMessage    `json:"body,omitempty"`
	Truncated  bool               `json:"truncated,omitempty"`
	paths      map[string]uint64
}

type diagnosticCollector struct {
	*diagnosticSnapshot
	seed      maphash.Seed
	remaining int
	nodes     int
}

func diagnosticBody(seed maphash.Seed, body []byte) diagnosticSnapshot {
	s := diagnosticSnapshot{Bytes: len(body), Digest: diagnosticDigest(seed, body), paths: make(map[string]uint64), Roles: make(map[string]int), Types: make(map[string]int)}
	if len(body) == 0 || len(body) > diagnosticScanLimit || !json.Valid(body) {
		s.Truncated = true
		return s
	}
	// 借用的字符串只在本函数内扫描；map 的键和 json.RawMessage 均独立于入站缓冲区。
	raw := strings.TrimSpace(openAIWSPayloadStringView(body))
	if !strings.HasPrefix(raw, "{") {
		s.Truncated = true
		return s
	}
	b := diagnosticCollector{diagnosticSnapshot: &s, seed: seed, remaining: 4096, nodes: 256}
	for _, key := range []string{"input", "messages"} {
		if input := gjson.Get(raw, key); input.IsArray() {
			b.scanHistory(input.Raw)
			break
		}
	}
	snapshot := b.value(raw, "", "", 0)
	encoded, err := json.Marshal(snapshot)
	if err != nil || len(encoded) > 10<<10 {
		s.Truncated = true
	} else {
		s.Body = encoded
	}
	return s
}

// 仅收集约定的协议字段；任意 metadata、工具对象的未知键、附件和供应商扩展不输出明文。
func diagnosticField(k string) bool {
	switch k {
	case "model", "type", "role", "instructions", "input", "messages", "content", "text", "summary", "reasoning", "effort", "include",
		"store", "stream", "generate", "parallel_tool_calls", "tool_choice", "tools", "additional_tools", "name", "description", "parameters",
		"properties", "required", "strict", "function", "arguments", "output", "tool_calls", "status", "format", "context_management",
		"truncation", "max_output_tokens", "temperature", "top_p", "service_tier", "encrypted_content", "previous_response_id", "conversation",
		"prompt_cache_key", "id", "call_id", "item_id", "tool_call_id", "file_id", "image_url", "file_data", "metadata", "client_metadata",
		"namespace", "action", "result", "detail", "verbosity":
		return true
	}
	return false
}

// 工具参数和输出可能是嵌套 JSON、带引号的命令、环境变量、私钥、URL 或多行配置。
// 命中敏感模式时整段舍弃，避免只隐藏前半个值、泄漏后续换行或拼接的 Cookie。
var diagnosticSensitiveText = regexp.MustCompile(`(?i)authorization|bearer|\bbasic\s|cookie|set[-_]cookie|(?:api|private|secret|access|ssh|signing|auth)[\s_\-]*key|password|passwd|passphrase|\bpwd\b|token|credential|secret|encrypted[\s_\-]*content|\bauth\b|\b(?:key|session|signature|sig|jwt)\s*["']?\s*[:=]|-----BEGIN|(?:sk|rk|pk|sess|ghp|ghs|github_pat|xox[baprs]|glpat|AKIA|ASIA)[-_]?[A-Za-z0-9_+/.=-]{6,}|[a-z][a-z0-9+.-]*://|(?:^|\s)-(?:u|p|H)\s|[A-Za-z0-9_+/=.-]{28,}|密码|密钥|令牌|凭据|口令|秘钥|\\u[0-9a-f]{4}|%[0-9a-f]{2}`)

var diagnosticPrivateText = regexp.MustCompile(`(?i)\b[\w.+-]+@[\w.-]+\.[a-z]{2,}|(?:^|[^0-9])(?:\+?\d[ ()-]*){10,15}(?:[^0-9]|$)|(?m:^\s*(?:export\s+)?[a-z_][a-z0-9_]*\s*=)`)

func diagnosticText(text string, limit int) (string, bool) {
	if len(text) > 8192 || !utf8.ValidString(text) {
		return "[omitted]", true
	}
	if diagnosticSensitiveText.MatchString(text) || diagnosticPrivateText.MatchString(text) {
		return "[REDACTED]", false
	}
	text = redactContentModerationSecrets(text)
	if len(text) <= limit {
		return text, false
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit], true
}

func (b *diagnosticCollector) summary(raw string) any {
	return map[string]any{"bytes": len(raw), "digest": strconv.FormatUint(maphash.String(b.seed, raw), 16)}
}

func (b *diagnosticCollector) value(raw, key, path string, depth int) any {
	// 即使子树用完预算，仍记录顶层字段摘要供前后对比。
	if depth == 1 {
		b.paths[path] = maphash.String(b.seed, raw)
	}
	if depth > 9 || (depth > 1 && b.nodes <= 0) {
		b.Truncated = true
		return nil
	}
	b.nodes--
	if depth > 1 && len(b.paths) < 128 {
		b.paths[path] = maphash.String(b.seed, raw)
	}
	switch key {
	case "encrypted_content":
		if b.History == nil {
			b.Encrypted++
		}
		return b.summary(raw)
	case "id", "call_id", "item_id", "tool_call_id", "previous_response_id", "conversation", "prompt_cache_key", "file_id":
		b.References++
		return b.summary(raw)
	case "image_url", "file_data", "metadata", "client_metadata":
		return b.summary(raw)
	}
	switch raw[0] {
	case '{', '[':
		return b.container(raw, path, depth)
	case '"':
		if len(raw) > 8192 || (b.remaining <= 0 && path != "model") {
			b.Truncated = true
			return b.summary(raw)
		}
		var text string
		if json.Unmarshal([]byte(raw), &text) != nil {
			b.Truncated = true
			return nil
		}
		if path == "input" && b.History == nil {
			b.Context = 1
		}
		// 二次编码的 JSON 不作为可信文本展开，含键值或秘密的内容保守省略。
		limit := min(512, b.remaining)
		if path == "model" {
			limit = 128
		}
		safe, cut := diagnosticText(text, limit)
		b.remaining -= len(safe)
		b.Truncated = b.Truncated || cut
		if path == "model" && len(safe) <= 128 {
			b.Model = safe
		}
		return safe
	case 't':
		return true
	case 'f':
		return false
	case 'n':
		return nil
	default:
		switch key {
		case "temperature", "top_p", "max_output_tokens":
			if len(raw) <= 12 {
				return json.Number(raw)
			}
		}
		return b.summary(raw)
	}
}

// 复用已有零拷贝 JSON 扫描器；先定位字段，再选择性解码。长历史保留末尾，便于查工具配对。
func (b *diagnosticCollector) container(raw, path string, depth int) any {
	object := raw[0] == '{'
	out := map[string]any{}
	const tail = 12
	var items [tail]string
	count := 0
	budget := len(raw) + 1
	for i := skipCanonicalJSONSpace(raw, 1); i < len(raw)-1; {
		key := ""
		if object {
			end, _, ok := scanCanonicalJSONString(raw, i)
			if !ok {
				b.Truncated = true
				break
			}
			if end-i <= 80 {
				_ = json.Unmarshal([]byte(raw[i:end]), &key)
			}
			i = skipCanonicalJSONSpace(raw, end) + 1
		}
		start, end, _, ok := scanCanonicalJSONValue(raw, i, 0, &budget)
		if !ok || end <= start {
			b.Truncated = true
			break
		}
		v := raw[start:end]
		if object {
			if diagnosticField(key) && (!isSensitiveKey(key) || key == "prompt_cache_key") {
				p := key
				if path != "" {
					p = path + "." + key
				}
				out[key] = b.value(v, key, p, depth+1)
			} else {
				b.Truncated = true
			}
		} else {
			items[count%tail] = v
			if count >= tail {
				b.Truncated = true
			}
		}
		count++
		if (object && count >= 96) || count >= 4096 || (depth > 0 && b.nodes <= 0) {
			b.Truncated = true
			break
		}
		i = skipCanonicalJSONSpace(raw, end)
		if i < len(raw) && raw[i] == ',' {
			i = skipCanonicalJSONSpace(raw, i+1)
		}
	}
	if object {
		return out
	}
	if path == "tools" {
		b.Tools = count
	}
	// 优先给最新一轮分配文本预算，展示仍按原始时序。
	arr := make([]any, min(count, tail))
	for n := count - 1; n >= count-len(arr); n-- {
		if b.nodes <= 0 {
			b.Truncated = true
			break
		}
		v := b.value(items[n%tail], "", path+"["+strconv.Itoa(n)+"]", depth+1)
		arr[n-(count-len(arr))] = v
	}
	return arr
}
