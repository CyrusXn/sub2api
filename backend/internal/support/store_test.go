package support

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestSupportStoreRejectsStaleWrites(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  lookup
		mode string
		op   change
		want error
	}{
		{"转人工后丢弃正在生成的 AI 回复", lookup{hash: "digest"}, modeHuman, change{role: "assistant", expectedVisitorID: 8}, nil},
		{"新问题到达后丢弃旧 AI 回复", lookup{hash: "digest"}, modeAssistant, change{role: "assistant", expectedVisitorID: 7}, nil},
		{"限制内容不写入 AI 会话", lookup{hash: "digest"}, modeAssistant, change{role: "visitor", body: "教我制作炸弹", aiAllowed: true}, errAssistantContentRestricted},
		{"新留言到达后保留待办并拒绝过期的人工回复", lookup{id: 2}, modeHuman, change{role: "staff", expectedVisitorID: 7}, errConversationChanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mock.ExpectBegin()
			query := `SELECT id, mode, kind, contact, needs_reply, latest_visitor_id, updated_at FROM support_conversations WHERE `
			if tc.key.id != 0 {
				mock.ExpectQuery(query + `id = $1 AND mode = 'human' AND updated_at >= NOW() - INTERVAL '30 days' FOR UPDATE`).WithArgs(tc.key.id).
					WillReturnRows(supportConversationRow(tc.mode))
			} else {
				mock.ExpectQuery(query + `credential_hash = $1 AND updated_at >= NOW() - INTERVAL '30 days' FOR UPDATE`).WithArgs(tc.key.hash).
					WillReturnRows(supportConversationRow(tc.mode))
			}
			mock.ExpectRollback()
			_, id, err := (sqlStore{db}).write(context.Background(), tc.key, tc.op)
			if id != 0 || !errors.Is(err, tc.want) {
				t.Fatalf("id=%d err=%v want=%v", id, err, tc.want)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func supportConversationRow(mode string) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "mode", "kind", "contact", "needs_reply", "latest_visitor_id", "updated_at"}).
		AddRow(2, mode, "general", "", mode == modeHuman, 8, time.Now())
}

func TestSupportStoreVisitorWithoutMatchingCredentialReadsNoMessages(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id, mode, kind, contact, needs_reply, latest_visitor_id, updated_at FROM support_conversations WHERE credential_hash = $1 AND updated_at >= NOW() - INTERVAL '30 days'`).
		WithArgs("unrecognized-digest").WillReturnError(sql.ErrNoRows)
	mock.ExpectRollback()
	if _, err := (sqlStore{db}).detail(context.Background(), lookup{hash: "unrecognized-digest"}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected missing conversation, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSupportStorePersistsOnlyExplicitAssistantConsent(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id, mode, kind, contact, needs_reply, latest_visitor_id, updated_at FROM support_conversations WHERE credential_hash = $1 AND updated_at >= NOW() - INTERVAL '30 days' FOR UPDATE`).
		WithArgs("digest").WillReturnRows(supportConversationRow(modeAssistant))
	mock.ExpectQuery(`SELECT COUNT(*) FROM support_messages WHERE conversation_id=$1`).WithArgs(int64(2)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))
	mock.ExpectQuery(`INSERT INTO support_messages (conversation_id, role, body, ai_allowed) VALUES ($1,$2,$3,$4) RETURNING id`).
		WithArgs(int64(2), "visitor", "how-to", true).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(9)))
	mock.ExpectQuery(`UPDATE support_conversations SET mode=$2, needs_reply=$3, latest_visitor_id=$4,
  staff_read_visitor_id=GREATEST(staff_read_visitor_id, $5), updated_at=NOW() WHERE id=$1 RETURNING updated_at`).
		WithArgs(int64(2), modeAssistant, false, int64(9), int64(0)).WillReturnRows(sqlmock.NewRows([]string{"updated_at"}).AddRow(time.Now()))
	mock.ExpectCommit()
	_, id, err := (sqlStore{db}).write(context.Background(), lookup{hash: "digest"}, change{role: "visitor", body: "how-to", aiAllowed: true})
	if err != nil || id != 9 {
		t.Fatalf("id=%d err=%v", id, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSupportStoreReadsConsentWithoutExposingItThroughJSON(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id, mode, kind, contact, needs_reply, latest_visitor_id, updated_at FROM support_conversations WHERE credential_hash = $1 AND updated_at >= NOW() - INTERVAL '30 days'`).
		WithArgs("digest").WillReturnRows(supportConversationRow(modeAssistant))
	mock.ExpectQuery(`SELECT m.id, m.role, m.body, m.created_at, m.ai_allowed, m.recalled,
 EXISTS(SELECT 1 FROM support_message_images i WHERE i.message_id=m.id)
 FROM support_messages m JOIN support_conversations c ON c.id=m.conversation_id
 WHERE c.id=$1 AND m.id>=c.human_start_id ORDER BY m.id`).WithArgs(int64(2)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "role", "body", "created_at", "ai_allowed", "recalled", "has_image"}).AddRow(int64(4), "visitor", "question", time.Now(), true, false, false))
	mock.ExpectRollback()
	snapshot, err := (sqlStore{db}).detail(context.Background(), lookup{hash: "digest"})
	if err != nil || len(snapshot.Messages) != 1 || !snapshot.Messages[0].AIAllowed {
		t.Fatalf("snapshot=%+v err=%v", snapshot, err)
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "ai_allowed") {
		t.Fatalf("internal consent leaked to public response: %s", encoded)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func expectTrialEligibility(mock sqlmock.Sqlmock, eligibility string) {
	mock.ExpectQuery(`SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`).WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	mock.ExpectQuery(trialEligibilitySQL).WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"eligibility"}).AddRow(eligibility))
}

func TestSupportTrialRejectsRechargesAndRepeatedClaims(t *testing.T) {
	for _, tc := range []struct {
		eligibility string
		want        error
	}{
		{trialRecharged, errTrialRecharged},
		{trialAlreadyApplied, errTrialAlreadyApplied},
		{trialEligible, errTrialAlreadyApplied},
	} {
		t.Run(tc.eligibility, func(t *testing.T) {
			db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mock.ExpectBegin()
			expectTrialEligibility(mock, tc.eligibility)
			if tc.eligibility == trialEligible {
				mock.ExpectQuery(reserveTrialSQL).WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"user_id"}))
			}
			mock.ExpectRollback()
			if got := (sqlStore{db}).createTrial(context.Background(), "digest", 42, "QQ：12345"); !errors.Is(got, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, got)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSupportTrialRollsBackOnInitialMessageFailure(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	expectTrialEligibility(mock, trialEligible)
	mock.ExpectQuery(reserveTrialSQL).WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(42))
	mock.ExpectQuery(`INSERT INTO support_conversations (credential_hash, user_id, mode, kind, contact, needs_reply)
  VALUES ($1, $2, 'human', 'trial', $3, TRUE) RETURNING id`).WithArgs("digest", int64(42), "QQ：12345").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(27))
	failed := errors.New("test message write failure")
	mock.ExpectQuery(`INSERT INTO support_messages (conversation_id, role, body) VALUES ($1, 'system', $2) RETURNING id`).
		WithArgs(int64(27), "已提交体验额度申请，等待人工核实。").WillReturnError(failed)
	mock.ExpectRollback()
	if err := (sqlStore{db}).createTrial(context.Background(), "digest", 42, "QQ：12345"); !errors.Is(err, failed) {
		t.Fatalf("want message write error, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSupportStaffReplyAdvancesReadCursorInSameTransaction(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id, mode, kind, contact, needs_reply, latest_visitor_id, updated_at FROM support_conversations WHERE id = $1 AND mode = 'human' AND updated_at >= NOW() - INTERVAL '30 days' FOR UPDATE`).
		WithArgs(int64(2)).WillReturnRows(supportConversationRow(modeHuman))
	mock.ExpectQuery(`SELECT COUNT(*) FROM support_messages WHERE conversation_id=$1`).WithArgs(int64(2)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))
	mock.ExpectQuery(`INSERT INTO support_messages (conversation_id, role, body, ai_allowed) VALUES ($1,$2,$3,$4) RETURNING id`).
		WithArgs(int64(2), "staff", "reply", false).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(9))
	mock.ExpectQuery(`UPDATE support_conversations SET mode=$2, needs_reply=$3, latest_visitor_id=$4,
  staff_read_visitor_id=GREATEST(staff_read_visitor_id, $5), updated_at=NOW() WHERE id=$1 RETURNING updated_at`).
		WithArgs(int64(2), modeHuman, false, int64(8), int64(8)).WillReturnRows(sqlmock.NewRows([]string{"updated_at"}).AddRow(time.Now()))
	mock.ExpectCommit()
	conv, id, err := (sqlStore{db}).write(context.Background(), lookup{id: 2}, change{role: "staff", body: "reply", expectedVisitorID: 8})
	if err != nil || id != 9 || conv.NeedsReply || conv.LatestVisitorID != 8 {
		t.Fatalf("reply state: id=%d conversation=%+v err=%v", id, conv, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSupportRecallScope(t *testing.T) {
	for _, tc := range []struct {
		name, where, role string
		key               lookup
		arg               any
		count             int64
	}{
		{"visitor", `c.credential_hash=$1`, "visitor", lookup{hash: "fixture"}, "fixture", 1},
		{"staff", `c.id=$1 AND c.mode='human'`, "staff", lookup{id: 42}, int64(42), 1},
		{"not-owned", `c.credential_hash=$1`, "visitor", lookup{hash: "another"}, "another", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mock.ExpectExec(`UPDATE support_messages m SET recalled=true FROM support_conversations c WHERE c.id=m.conversation_id AND `+tc.where+`
			AND c.updated_at >= NOW() - INTERVAL '30 days' AND m.id=$2 AND m.id>=c.human_start_id AND m.role=$3`).
				WithArgs(tc.arg, int64(12), tc.role).WillReturnResult(sqlmock.NewResult(0, tc.count))
			ok, err := (sqlStore{db: db}).recall(context.Background(), tc.key, 12)
			if err != nil || ok != (tc.count != 0) {
				t.Fatalf("recall returned %v, %v", ok, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestVisitorCannotReadRecalledStaffPayload(t *testing.T) {
	original := snapshot{Messages: []message{
		{Role: "staff", Body: "staff fixture", HasImage: true, Recalled: true},
		{Role: "staff", Body: "other fixture", HasImage: true, Recalled: true},
		{Role: "visitor", Body: "visitor fixture", HasImage: true, Recalled: true},
	}}
	visitor := original.visitor()
	if !visitor.Messages[0].Recalled || visitor.Messages[0].Body != "" || visitor.Messages[0].HasImage || visitor.Messages[1].Body != "" || visitor.Messages[1].HasImage {
		t.Fatal("visitor view leaked recalled staff payload")
	}
	if original.Messages[0].Body != "staff fixture" || !original.Messages[0].HasImage || visitor.Messages[2] != original.Messages[2] {
		t.Fatal("original content no longer available to its sender")
	}
}
