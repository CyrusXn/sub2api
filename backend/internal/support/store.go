package support

import (
	"context"
	"database/sql"
	"errors"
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

func (s sqlStore) create(ctx context.Context, hash string, userID int64) error {
	// 分批清理过期会话，避免额外后台调度。失败不影响新咨询，读写仍强制检查过期。
	_, _ = s.db.ExecContext(ctx, `DELETE FROM support_conversations WHERE id IN (
  SELECT id FROM support_conversations WHERE updated_at < NOW() - INTERVAL '30 days'
  ORDER BY updated_at LIMIT 20 FOR UPDATE SKIP LOCKED) AND updated_at < NOW() - INTERVAL '30 days'`)
	_, err := s.db.ExecContext(ctx, `INSERT INTO support_conversations (credential_hash, user_id) VALUES ($1, NULLIF($2, 0))`, hash, userID)
	return err
}

// 与站内充值历史保持同一口径，不使用余额或累计入账（后者也包含返利转入）。
const trialEligibilitySQL = `SELECT CASE
  WHEN EXISTS (SELECT 1 FROM support_trial_claims WHERE user_id=u.id) THEN 'already_applied'
  WHEN EXISTS (SELECT 1 FROM payment_orders p
    WHERE p.user_id=u.id AND p.order_type='balance' AND p.amount>0 AND p.completed_at IS NOT NULL)
    OR EXISTS (SELECT 1 FROM redeem_codes r
    WHERE r.used_by=u.id AND r.status='used' AND r.type IN ('balance','admin_balance') AND r.value>0
      AND NOT EXISTS (SELECT 1 FROM dashboard_business_credit_grants g WHERE g.entry_id=r.id)) THEN 'recharged'
  ELSE 'eligible' END
FROM users u WHERE u.id=$1 AND u.deleted_at IS NULL`

func (s sqlStore) trialEligibility(ctx context.Context, userID int64) (string, error) {
	var eligibility string
	err := s.db.QueryRowContext(ctx, trialEligibilitySQL, userID).Scan(&eligibility)
	return eligibility, err
}

const reserveTrialSQL = `INSERT INTO support_trial_claims (user_id) VALUES ($1) ON CONFLICT (user_id) DO NOTHING RETURNING user_id`

func (s sqlStore) createTrial(ctx context.Context, hash string, userID int64, contact string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 先锁账号，再用新快照读取流水，避免在已开始入账时读到入账前的数据。
	var lockedUser int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, userID).Scan(&lockedUser); err != nil {
		return err
	}
	var eligibility string
	if err = tx.QueryRowContext(ctx, trialEligibilitySQL, userID).Scan(&eligibility); err != nil {
		return err
	}
	switch eligibility {
	case trialAlreadyApplied:
		return errTrialAlreadyApplied
	case trialRecharged:
		return errTrialRecharged
	case trialEligible:
	default:
		return errors.New("unexpected trial eligibility")
	}
	var claimedID int64
	if err = tx.QueryRowContext(ctx, reserveTrialSQL, userID).Scan(&claimedID); errors.Is(err, sql.ErrNoRows) {
		return errTrialAlreadyApplied
	} else if err != nil {
		return err
	}
	var id, messageID int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO support_conversations (credential_hash, user_id, mode, kind, contact, needs_reply)
  VALUES ($1, $2, 'human', 'trial', $3, TRUE) RETURNING id`, hash, userID, contact).Scan(&id); err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, `INSERT INTO support_messages (conversation_id, role, body) VALUES ($1, 'system', $2) RETURNING id`,
		id, "已提交体验额度申请，等待人工核实。").Scan(&messageID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE support_conversations SET latest_visitor_id=$2 WHERE id=$1`, id, messageID); err != nil {
		return err
	}
	return tx.Commit()
}

// 普通转接的系统提示不计入未读；独立申领用一条系统消息表示申请本身。
const unreadCountSQL = `(SELECT COUNT(*) FROM support_messages m WHERE m.conversation_id=c.id
  AND m.id >= c.human_start_id AND m.id > c.staff_read_visitor_id AND (m.role='visitor' OR (c.kind='trial' AND m.role='system')))`

const staffFieldsSQL = `COALESCE(u.email,''), COALESCE(u.username,''), ` + unreadCountSQL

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
	out := snapshot{conversation: conv, Messages: []message{}}
	if key.id != 0 {
		out.staffFields = &staffFields{}
		if err := tx.QueryRowContext(ctx, `SELECT `+staffFieldsSQL+`, c.visitor_read_staff_id FROM support_conversations c
  LEFT JOIN users u ON u.id=c.user_id WHERE c.id=$1`, conv.ID).Scan(&out.Account, &out.Username, &out.UnreadCount, &out.VisitorReadStaffID); err != nil {
			return snapshot{}, err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.id, m.role, m.body, m.created_at, m.ai_allowed, m.recalled,
 (SELECT COUNT(*) FROM support_message_images i WHERE i.message_id=m.id)
 FROM support_messages m JOIN support_conversations c ON c.id=m.conversation_id
 WHERE c.id=$1 AND m.id>=c.human_start_id ORDER BY m.id`, conv.ID)
	if err != nil {
		return snapshot{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item message
		if err := rows.Scan(&item.ID, &item.Role, &item.Body, &item.CreatedAt, &item.AIAllowed, &item.Recalled, &item.ImageCount); err != nil {
			return snapshot{}, err
		}
		item.HasImage = item.ImageCount > 0
		out.Messages = append(out.Messages, item)
	}
	return out, rows.Err()
}

func (s sqlStore) inbox(ctx context.Context, offset int) ([]inboxItem, error) {
	// 收件箱不主动下发所有访客的联系方式。
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.mode, c.kind, '', c.needs_reply, c.latest_visitor_id, c.updated_at, `+staffFieldsSQL+`
  FROM (SELECT * FROM support_conversations WHERE mode='human' AND `+liveConversation+`
    ORDER BY updated_at DESC, id DESC LIMIT 51 OFFSET $1) c
  LEFT JOIN users u ON u.id=c.user_id ORDER BY c.updated_at DESC, c.id DESC`, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []inboxItem{}
	for rows.Next() {
		var item inboxItem
		if err := rows.Scan(&item.ID, &item.Mode, &item.Kind, &item.Contact, &item.NeedsReply, &item.LatestVisitorID, &item.UpdatedAt,
			&item.Account, &item.Username, &item.UnreadCount); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s sqlStore) unread(ctx context.Context) ([]unreadItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.mode, c.kind, c.needs_reply, c.latest_visitor_id, c.updated_at, `+unreadCountSQL+`
  FROM support_conversations c WHERE c.mode='human' AND c.latest_visitor_id > c.staff_read_visitor_id AND `+liveConversation+`
  ORDER BY c.updated_at DESC, c.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []unreadItem{}
	for rows.Next() {
		var item unreadItem
		if err := rows.Scan(&item.ID, &item.Mode, &item.Kind, &item.NeedsReply, &item.LatestVisitorID, &item.UpdatedAt, &item.UnreadCount); err != nil {
			return nil, err
		}
		if item.UnreadCount > 0 {
			out = append(out, item)
		}
	}
	return out, rows.Err()
}

func (s sqlStore) recall(ctx context.Context, key lookup, id int64) (bool, error) {
	where, arg, role := `c.credential_hash=$1`, any(key.hash), "visitor"
	if key.id > 0 {
		where, arg, role = `c.id=$1 AND c.mode='human'`, key.id, "staff"
	}
	// 不改变原消息、活动时间或未读游标。保留原文供发送方重新编辑。
	result, err := s.db.ExecContext(ctx, `UPDATE support_messages m SET recalled=true
 FROM support_conversations c WHERE c.id=m.conversation_id AND `+where+`
 AND c.`+liveConversation+` AND m.id=$2 AND m.id>=c.human_start_id AND m.role=$3`, arg, id, role)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count != 0, err
}

func (s sqlStore) markVisitorRead(ctx context.Context, hash string, cursor int64) error {
	// 仅确认当前凭证所属的人工回复，不刷新会话时间或更改客服待回复状态。
	result, err := s.db.ExecContext(ctx, `UPDATE support_conversations c
  SET visitor_read_staff_id=GREATEST(c.visitor_read_staff_id, $2)
  WHERE c.credential_hash=$1 AND c.mode='human' AND `+liveConversation+`
  AND EXISTS (SELECT 1 FROM support_messages m WHERE m.conversation_id=c.id
    AND m.id=$2 AND m.id>=c.human_start_id AND m.role='staff')`, hash, cursor)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return errInvalidReadCursor
	}
	return nil
}

func (s sqlStore) markRead(ctx context.Context, id, cursor int64) error {
	// 只读到客户端确实看到的那条消息；在此之后到达的消息仍为未读。
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	conv, err := findConversation(ctx, tx, lookup{id: id}, true)
	if err != nil {
		return err
	}
	var valid bool
	if cursor <= conv.LatestVisitorID {
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM support_messages
  WHERE conversation_id=$1 AND id=$2 AND role IN ('visitor','system'))`, id, cursor).Scan(&valid)
		if err != nil {
			return err
		}
	}
	if !valid {
		return errInvalidReadCursor
	}
	if _, err = tx.ExecContext(ctx, `UPDATE support_conversations SET staff_read_visitor_id=GREATEST(staff_read_visitor_id,$2) WHERE id=$1`, id, cursor); err != nil {
		return err
	}
	return tx.Commit()
}

type change struct {
	role, body        string
	expectedVisitorID int64
	aiAllowed         bool
	images            [][]byte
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
	if len(op.images) > 0 {
		if conv.Mode != modeHuman {
			return conv, 0, errConversationChanged
		}
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM support_message_images i JOIN support_messages m ON m.id=i.message_id WHERE m.conversation_id=$1`, conv.ID).Scan(&count); err != nil {
			return conv, 0, err
		}
		if count+len(op.images) > 10 {
			return conv, 0, errImageLimit
		}
	}
	var readCursor int64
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
		readCursor = conv.LatestVisitorID
	case "system":
		if !conv.handoff() {
			return conv, 0, nil
		}
	case "visitor":
		if conv.Mode == modeHuman {
			conv.NeedsReply = true
		} else if conv.Mode == modeAssistant && disallowedAssistantQuestion(op.body) {
			return conv, 0, errAssistantContentRestricted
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
	for index, image := range op.images {
		if _, err = tx.ExecContext(ctx, `INSERT INTO support_message_images (message_id, image_index, content) VALUES ($1,$2,$3)`, messageID, index, image); err != nil {
			return conv, 0, err
		}
	}
	if op.role == "system" {
		if _, err = tx.ExecContext(ctx, `UPDATE support_conversations SET human_start_id=$2 WHERE id=$1`, conv.ID, messageID); err != nil {
			return conv, 0, err
		}
	}
	if op.role == "visitor" || op.role == "system" {
		conv.LatestVisitorID = messageID
	}
	err = tx.QueryRowContext(ctx, `UPDATE support_conversations SET mode=$2, needs_reply=$3, latest_visitor_id=$4,
  staff_read_visitor_id=GREATEST(staff_read_visitor_id, $5), updated_at=NOW() WHERE id=$1 RETURNING updated_at`,
		conv.ID, conv.Mode, conv.NeedsReply, conv.LatestVisitorID, readCursor).Scan(&conv.UpdatedAt)
	if err != nil {
		return conv, 0, err
	}
	return conv, messageID, tx.Commit()
}
