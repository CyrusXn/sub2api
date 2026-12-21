package service

import (
	"hash/maphash"
	"net/http"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

// 只在本轮内比较，不把任何认证值、认证指纹或回合标识写进诊断数据。
type diagnosticTransportComparison struct{ auth, turn, session uint64 }
type diagnosticTransportState struct {
	AuthPresent    bool  `json:"auth_present"`
	TurnPresent    bool  `json:"turn_present"`
	SessionPresent bool  `json:"session_present"`
	AuthChanged    *bool `json:"auth_changed,omitempty"`
	TurnChanged    *bool `json:"turn_changed,omitempty"`
	SessionChanged *bool `json:"session_changed,omitempty"`
}

func (d *openAIDiagnostics) compareTransport(h http.Header) *diagnosticTransportState {
	prev := d.previousTransport
	d.previousTransport = nil
	if h == nil {
		return nil
	}
	compare := func(names ...string) (bool, uint64) {
		var m maphash.Hash
		m.SetSeed(d.seed)
		present := false
		for _, name := range names {
			for _, v := range h.Values(name) {
				if v != "" {
					present = true
					m.WriteString(name)
					m.WriteByte(0)
					m.WriteString(v)
					m.WriteByte(0)
				}
			}
		}
		return present, m.Sum64()
	}
	var out diagnosticTransportState
	var cur diagnosticTransportComparison
	out.AuthPresent, cur.auth = compare("Authorization", "X-Api-Key")
	out.TurnPresent, cur.turn = compare(openAICodexTurnStateHeader)
	out.SessionPresent, cur.session = compare("session_id", "conversation_id", "X-Session-Id")
	if prev != nil {
		a, t, s := prev.auth != cur.auth, prev.turn != cur.turn, prev.session != cur.session
		out.AuthChanged, out.TurnChanged, out.SessionChanged = &a, &t, &s
	}
	d.previousTransport = &cur
	return &out
}

// 正文预览受预算限制；结构证据独立统计，避免只看末尾把早先的工具调用误判为丢失。
type diagnosticHistory struct {
	Scanned         int    `json:"scanned"`
	Paired          int    `json:"paired"`
	Pending         int    `json:"pending_calls"`
	Unmatched       int    `json:"unmatched_results"`
	Duplicate       int    `json:"duplicate_calls"`
	Invalid         int    `json:"missing_call_ids"`
	EncryptedBytes  int    `json:"encrypted_bytes"`
	EncryptedDigest string `json:"encrypted_digest,omitempty"`
	Incomplete      bool   `json:"incomplete,omitempty"`
	Issues          []int  `json:"issue_indexes,omitempty"`
	items           []uint64
}

func (b *diagnosticCollector) scanHistory(raw string) {
	h := &diagnosticHistory{}
	b.History = h
	calls := make(map[uint64]string)
	var encrypted maphash.Hash
	encrypted.SetSeed(b.seed)
	issue := func(i int) {
		if len(h.Issues) < 32 {
			h.Issues = append(h.Issues, i)
		} else {
			b.Truncated = true
		}
	}
	pair := func(i int, kind, id string, output bool) {
		if strings.TrimSpace(id) == "" {
			h.Invalid++
			issue(i)
			return
		}
		ref := maphash.String(b.seed, id)
		if output {
			if calls[ref] != kind {
				h.Unmatched++
				issue(i)
				return
			}
			calls[ref] = "done"
			h.Paired++
			h.Pending--
			return
		}
		if calls[ref] != "" {
			h.Duplicate++
			issue(i)
			return
		}
		calls[ref] = kind
		h.Pending++
	}
	gjson.Parse(raw).ForEach(func(_, item gjson.Result) bool {
		i := h.Scanned
		if i >= 4096 {
			h.Incomplete = true
			b.Truncated = true
			return false
		}
		h.Scanned++
		h.items = append(h.items, maphash.String(b.seed, item.Raw))
		if !item.IsObject() {
			return true
		}
		role, kind := item.Get("role").Str, item.Get("type").Str
		switch role {
		case "user", "assistant", "developer", "system", "tool":
			b.Roles[role]++
		case "":
		default:
			b.Roles["other"]++
		}
		switch kind {
		case "message", "reasoning", "compaction", "function_call", "function_call_output", "custom_tool_call", "custom_tool_call_output", "item_reference", "additional_tools", "tool_search_call", "tool_search_output":
			b.Types[kind]++
		case "":
		default:
			b.Types["other"]++
		}
		if field := item.Get("encrypted_content"); field.Exists() && field.Type != gjson.Null {
			b.Encrypted++
			h.EncryptedBytes += len(field.Raw)
			encrypted.WriteString(field.Raw)
			encrypted.WriteByte(0)
		}
		switch kind {
		case "function_call", "custom_tool_call":
			pair(i, kind, item.Get("call_id").Str, false)
		case "function_call_output", "custom_tool_call_output":
			pair(i, strings.TrimSuffix(kind, "_output"), item.Get("call_id").Str, true)
		default:
			if role == "tool" {
				pair(i, "function_call", item.Get("tool_call_id").Str, true)
			}
			if role == "assistant" {
				item.Get("tool_calls").ForEach(func(_, call gjson.Result) bool {
					if len(calls) >= 4096 {
						h.Incomplete = true
						b.Truncated = true
						return false
					}
					b.Types["function_call"]++
					pair(i, "function_call", call.Get("id").Str, false)
					return true
				})
			}
		}
		return true
	})
	if h.EncryptedBytes > 0 {
		h.EncryptedDigest = strconv.FormatUint(encrypted.Sum64(), 16)
	}
	b.Context = h.Scanned
}
