package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// receiptRank orders how far a message has travelled. WhatsApp never goes back,
// so a later receipt for the same recipient only counts when it reaches further.
var receiptRank = map[string]int{"delivered": 1, "read": 2, "played": 3}

const receiptRankSQL = `CASE %s.status WHEN 'delivered' THEN 1 WHEN 'read' THEN 2 WHEN 'played' THEN 3 ELSE 0 END`

// UpsertMessageReceipt records what one recipient reported about one message.
func (d *DB) UpsertMessageReceipt(chatJID, msgID, recipientJID, status string, ts time.Time) error {
	recipientJID = strings.TrimSpace(recipientJID)
	if recipientJID == "" {
		return fmt.Errorf("recipient JID is required")
	}
	return d.upsertMessageReceipt(chatJID, "", msgID, recipientJID, status, ts)
}

// UpsertDirectMessageReceipt tries the preferred chat and then its known alias.
// The matched chat is also the recipient, regardless of which device reported.
func (d *DB) UpsertDirectMessageReceipt(chatJID, alternateChatJID, msgID, status string, ts time.Time) error {
	return d.upsertMessageReceipt(chatJID, alternateChatJID, msgID, "", status, ts)
}

func (d *DB) upsertMessageReceipt(chatJID, alternateChatJID, msgID, recipientJID, status string, ts time.Time) error {
	chatJID = strings.TrimSpace(chatJID)
	msgID = strings.TrimSpace(msgID)
	status = strings.ToLower(strings.TrimSpace(status))
	if chatJID == "" || msgID == "" {
		return fmt.Errorf("chat JID and message ID are required")
	}
	rank, ok := receiptRank[status]
	if !ok {
		return fmt.Errorf("unknown receipt status %q", status)
	}
	query := `
		INSERT INTO message_receipts(chat_jid, msg_id, recipient_jid, status, ts)
		SELECT chat_jid, msg_id, COALESCE(NULLIF(?, ''), chat_jid), ?, ?
		FROM messages WHERE chat_jid IN (?, ?) AND msg_id = ? AND from_me = 1
		ORDER BY chat_jid = ? DESC LIMIT 1
		ON CONFLICT(chat_jid, msg_id, recipient_jid) DO UPDATE SET
			status = excluded.status,
			ts = excluded.ts
		WHERE ? > CASE message_receipts.status
			WHEN 'delivered' THEN 1 WHEN 'read' THEN 2 WHEN 'played' THEN 3 ELSE 0 END
	`
	args := []any{recipientJID, status, unix(ts), chatJID, alternateChatJID, msgID, chatJID, rank}
	// Only a message of ours that we hold can carry a state worth showing: a
	// report about anything else says nothing about our own ticks.
	if recipientJID != "" {
		_, err := d.sql.ExecContext(storeCtx(), query, args...)
		return err
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Direct receipts key the recipient as the chat. Older unmapped LID rows
	// kept the reporting device in the JID, and a later insert would otherwise
	// sit beside them: two "recipients" in a one-to-one chat, with the weaker
	// leftover row pinning the aggregate at delivered.
	if err := collapseDirectReceiptDeviceRows(tx, chatJID, alternateChatJID, msgID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(storeCtx(), query, args...); err != nil {
		return err
	}
	return tx.Commit()
}

func collapseDirectReceiptDeviceRows(tx *sql.Tx, chatJID, alternateChatJID, msgID string) error {
	deviceRow := `
		chat_jid IN (?, ?) AND msg_id = ?
		AND recipient_jid != chat_jid
		AND (
			recipient_jid GLOB replace(chat_jid, '@', ':*@')
			OR recipient_jid GLOB replace(?, '@', ':*@')
			OR recipient_jid GLOB replace(?, '@', ':*@')
		)`
	if _, err := tx.ExecContext(storeCtx(), fmt.Sprintf(`
		INSERT INTO message_receipts(chat_jid, msg_id, recipient_jid, status, ts)
		SELECT chat_jid, msg_id, chat_jid, status, ts
		FROM message_receipts
		WHERE %s
		ORDER BY %s DESC, ts DESC
		LIMIT 1
		ON CONFLICT(chat_jid, msg_id, recipient_jid) DO UPDATE SET
			status = CASE WHEN %s > %s THEN excluded.status ELSE message_receipts.status END,
			ts = CASE WHEN %s > %s THEN excluded.ts ELSE message_receipts.ts END
	`, deviceRow,
		fmt.Sprintf(receiptRankSQL, "message_receipts"),
		fmt.Sprintf(receiptRankSQL, "excluded"), fmt.Sprintf(receiptRankSQL, "message_receipts"),
		fmt.Sprintf(receiptRankSQL, "excluded"), fmt.Sprintf(receiptRankSQL, "message_receipts"),
	), chatJID, alternateChatJID, msgID, chatJID, alternateChatJID); err != nil {
		return err
	}
	_, err := tx.ExecContext(storeCtx(), `DELETE FROM message_receipts WHERE `+deviceRow,
		chatJID, alternateChatJID, msgID, chatJID, alternateChatJID)
	return err
}

// MessageReceiptCounts is how many recipients have reached each state.
type MessageReceiptCounts struct {
	Delivered int
	Read      int
}

// MessageReceipts reports the counts for one message, for callers that hold a
// message without its list columns.
func (d *DB) MessageReceipts(chatJID, msgID string) (MessageReceiptCounts, error) {
	var counts MessageReceiptCounts
	err := d.sql.QueryRowContext(storeCtx(), `
		SELECT COUNT(*), COALESCE(SUM(CASE WHEN status IN ('read','played') THEN 1 ELSE 0 END), 0)
		FROM message_receipts WHERE chat_jid = ? AND msg_id = ?
	`, strings.TrimSpace(chatJID), strings.TrimSpace(msgID)).Scan(&counts.Delivered, &counts.Read)
	if err != nil {
		return MessageReceiptCounts{}, err
	}
	return counts, nil
}
