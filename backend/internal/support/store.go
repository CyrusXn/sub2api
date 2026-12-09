package support

import (
	"context"
	"database/sql"
)

const conversationColumns = `id, mode, kind, contact, needs_reply, latest_visitor_id, updated_at`
const liveConversation = `updated_at >= NOW() - INTERVAL '30 days'`

type lookup struct {
	hash string
	id   int64
}

func findConversation(ctx context.Context, tx *sql.Tx, key lookup, lock bool) (conversation, error) {
	where, arg := `credential_hash = $1`, any(key.hash)
	if key.id > 0 {
		where, arg = `id = $1 AND mode = 'human'`, key.id
	}
	query := `SELECT ` + conversationColumns + ` FROM support_conversations WHERE ` + where + ` AND ` + liveConversation
	if lock {
		query += ` FOR UPDATE`
	}
	return scanConversation(tx.QueryRowContext(ctx, query, arg))
}

type sqlStore struct{ db *sql.DB }

func (s sqlStore) create(ctx context.Context, hash string) error {
	// 分批清理过期会话，避免额外后台调度。失败不影响新咨询，读写仍强制检查过期。
	_, _ = s.db.ExecContext(ctx, `DELETE FROM support_conversations WHERE id IN (
  SELECT id FROM support_conversations WHERE updated_at < NOW() - INTERVAL '30 days'
  ORDER BY updated_at LIMIT 20 FOR UPDATE SKIP LOCKED) AND updated_at < NOW() - INTERVAL '30 days'`)
	_, err := s.db.ExecContext(ctx, `INSERT INTO support_conversations (credential_hash) VALUES ($1)`, hash)
	return err
}

func (s sqlStore) detail(ctx context.Context, key lookup) (snapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return snapshot{}, err
	}
	defer tx.Rollback()
	conv, err := findConversation(ctx, tx, key, false)
	if err != nil {
		return snapshot{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, role, body, created_at, ai_allowed FROM support_messages WHERE conversation_id=$1 ORDER BY id`, conv.ID)
	if err != nil {
		return snapshot{}, err
	}
	defer rows.Close()
	out := snapshot{conversation: conv, Messages: []message{}}
	for rows.Next() {
		var item message
		if err := rows.Scan(&item.ID, &item.Role, &item.Body, &item.CreatedAt, &item.AIAllowed); err != nil {
			return snapshot{}, err
		}
		out.Messages = append(out.Messages, item)
	}
	return out, rows.Err()
}

func (s sqlStore) inbox(ctx context.Context, offset int) ([]conversation, error) {
	// 收件箱不主动下发所有访客的联系方式。
	rows, err := s.db.QueryContext(ctx, `SELECT id, mode, kind, '', needs_reply, latest_visitor_id, updated_at
  FROM support_conversations WHERE mode='human' AND `+liveConversation+`
  ORDER BY needs_reply DESC, updated_at DESC, id DESC LIMIT 51 OFFSET $1`, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []conversation{}
	for rows.Next() {
		item, err := scanConversation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

type change struct {
	role, body, kind, contact string
	expectedVisitorID         int64
	aiAllowed                 bool
}

func (s sqlStore) write(ctx context.Context, key lookup, op change) (conversation, int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return conversation{}, 0, err
	}
	defer tx.Rollback()
	conv, err := findConversation(ctx, tx, key, true)
	if err != nil {
		return conversation{}, 0, err
	}
	switch op.role {
	case "assistant":
		// 生成回复期间若已经转人工或收到下一条咨询，不追加过时的答复。
		if conv.Mode != modeAssistant || conv.LatestVisitorID != op.expectedVisitorID {
			return conv, 0, nil
		}
	case "staff":
		if conv.LatestVisitorID != op.expectedVisitorID {
			return conv, 0, errConversationChanged
		}
		conv.NeedsReply = false
	case "system":
		if !conv.handoff(op.kind, op.contact) {
			return conv, 0, nil
		}
	case "visitor":
		if conv.Mode == modeHuman {
			conv.NeedsReply = true
		}
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM support_messages WHERE conversation_id=$1`, conv.ID).Scan(&count); err != nil {
		return conv, 0, err
	}
	// 给转人工与客服回复预留空间，不能因访客刷到上限阻止人工处理。
	if count >= maxStoredMessages || op.role == "visitor" && count >= maxStoredMessages-10 || op.role == "assistant" && count >= maxStoredMessages-10 {
		return conv, 0, errConversationFull
	}
	var messageID int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO support_messages (conversation_id, role, body, ai_allowed) VALUES ($1,$2,$3,$4) RETURNING id`, conv.ID, op.role, op.body, conv.Mode == modeAssistant && op.aiAllowed).Scan(&messageID); err != nil {
		return conv, 0, err
	}
	if op.role == "visitor" || op.role == "system" {
		conv.LatestVisitorID = messageID
	}
	err = tx.QueryRowContext(ctx, `UPDATE support_conversations SET mode=$2, kind=$3, contact=$4, needs_reply=$5, latest_visitor_id=$6, updated_at=NOW() WHERE id=$1 RETURNING updated_at`,
		conv.ID, conv.Mode, conv.Kind, conv.Contact, conv.NeedsReply, conv.LatestVisitorID).Scan(&conv.UpdatedAt)
	if err != nil {
		return conv, 0, err
	}
	return conv, messageID, tx.Commit()
}
