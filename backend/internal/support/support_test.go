package support

import (
	"testing"
	"time"
	"unicode/utf8"
)

func TestBusinessHours(t *testing.T) {
	for _, tc := range []struct {
		at   string
		open bool
	}{
		{"2026-12-07T00:59:59Z", false}, {"2026-12-07T01:00:00Z", true}, {"2026-12-07T03:29:59Z", true}, {"2026-12-07T03:30:00Z", false}, {"2026-12-07T05:59:59Z", false}, {"2026-12-07T06:00:00Z", true}, {"2026-12-07T09:30:00Z", false}, {"2026-12-12T01:00:00Z", false},
		// 法定节假日即使落在工作日也暂停人工接待。
		{"2026-10-05T02:00:00Z", false},
		// 调休工作日即使落在周末也开放人工接待。
		{"2026-10-10T02:00:00Z", true},
		// 2027 年国务院办公厅公布的全部放假日期与调休工作日。
		{"2027-01-01T02:00:00Z", false}, {"2027-01-02T02:00:00Z", false}, {"2027-01-03T02:00:00Z", false},
		{"2027-01-31T02:00:00Z", true},
		{"2027-02-05T02:00:00Z", false}, {"2027-02-06T02:00:00Z", false}, {"2027-02-07T02:00:00Z", false},
		{"2027-02-08T02:00:00Z", false}, {"2027-02-09T02:00:00Z", false}, {"2027-02-10T02:00:00Z", false},
		{"2027-02-11T02:00:00Z", false}, {"2027-02-12T02:00:00Z", false}, {"2027-02-13T02:00:00Z", false},
		{"2027-02-14T02:00:00Z", true},
		{"2027-04-03T02:00:00Z", false}, {"2027-04-04T02:00:00Z", false}, {"2027-04-05T02:00:00Z", false},
		{"2027-05-01T02:00:00Z", false}, {"2027-05-02T02:00:00Z", false}, {"2027-05-03T02:00:00Z", false},
		{"2027-05-04T02:00:00Z", false}, {"2027-05-05T02:00:00Z", false}, {"2027-05-08T02:00:00Z", true},
		{"2027-06-09T02:00:00Z", false}, {"2027-09-15T02:00:00Z", false}, {"2027-09-26T02:00:00Z", true},
		{"2027-10-01T02:00:00Z", false}, {"2027-10-02T02:00:00Z", false}, {"2027-10-03T02:00:00Z", false},
		{"2027-10-04T02:00:00Z", false}, {"2027-10-05T02:00:00Z", false}, {"2027-10-06T02:00:00Z", false},
		{"2027-10-07T02:00:00Z", false}, {"2027-10-09T02:00:00Z", true},
	} {
		now, _ := time.Parse(time.RFC3339, tc.at)
		if isOpen(now) != tc.open {
			t.Errorf("%s: want %v", tc.at, tc.open)
		}
	}
}

func TestVisitorCredentials(t *testing.T) {
	one, hash, err := newCredential()
	if err != nil {
		t.Fatal(err)
	}
	two, _, err := newCredential()
	if err != nil || one == two || one == hash || credentialDigest(one) != hash || credentialDigest(two) == hash {
		t.Fatal("credentials not isolated")
	}
	if credentialDigest("1") == "" && credentialDigest(one+"!") == "" {
		return
	}
	t.Fatal("invalid credential accepted")
}

func TestHandoffState(t *testing.T) {
	s := conversation{Mode: modeAssistant}
	if !s.handoff("", "") || s.Mode != modeHuman || !s.NeedsReply {
		t.Fatal(s)
	}
	s.NeedsReply = false
	if s.handoff("", "") || s.NeedsReply {
		t.Fatal("repeat handoff requeued the conversation")
	}
	if !s.handoff("trial", "QQ 12345678") || s.Contact == "" || s.Kind != "trial" || !s.NeedsReply {
		t.Fatal(s)
	}
	if s.handoff("trial", "QQ 12345678") {
		t.Fatal("duplicate trial handoff")
	}
}

func TestBoundedUnicodeText(t *testing.T) {
	if !utf8.ValidString(limitText("A中文", 2)) || limitText("A中文", 2) != "A中" {
		t.Fatal("must bound by characters")
	}
}

func TestAssistantTurnsUseOnlyRecentVisitorAndAssistantMessages(t *testing.T) {
	messages := make([]message, 17)
	for i := range messages {
		messages[i] = message{ID: int64(i + 1), Role: "visitor", Body: "问题", AIAllowed: true}
	}
	messages[1].Role = "assistant"
	messages[2].Role = "staff"
	messages[3].Role = "system"
	messages[4].Body = "未授权消息"
	messages[4].AIAllowed = false
	messages[16].Body = "新问题"

	got := assistantTurns(messages, 16)
	if len(got) != 12 {
		t.Fatalf("want last 12 conversational turns, got %d", len(got))
	}
	if got[0].Role != "assistant" || got[0].Content != "问题" {
		t.Fatalf("unexpected first retained turn: %#v", got[0])
	}
	for _, item := range got {
		if item.Role == "staff" || item.Role == "system" || item.Content == "未授权消息" {
			t.Fatalf("private/support-only role leaked into model context: %#v", item)
		}
	}
	got = assistantTurns(messages, 10)
	if len(got) != 7 {
		t.Fatalf("want 7 consented conversational turns by message 10, got %d", len(got))
	}
	for _, item := range got {
		if item.Content == "新问题" {
			t.Fatal("future visitor message leaked into an earlier concurrent request")
		}
	}
}
