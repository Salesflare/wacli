package store

import (
	"database/sql"
	"errors"
	"strings"
)

func migrateMessageAssociations(d *DB) error {
	hasMessages, err := d.tableExists("messages")
	if err != nil || !hasMessages {
		return err
	}
	_, err = d.sql.Exec(`
		CREATE TABLE IF NOT EXISTS message_associations (
			chat_jid TEXT NOT NULL,
			msg_id TEXT NOT NULL,
			parent_msg_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			PRIMARY KEY (chat_jid, msg_id),
			FOREIGN KEY (chat_jid, msg_id) REFERENCES messages(chat_jid, msg_id) ON DELETE CASCADE
		)
	`)
	return err
}

// recordMessageAssociation keeps what a message belongs to. WhatsApp sets it once,
// so a replay changes nothing.
func recordMessageAssociation(tx *sql.Tx, chatJID, msgID, parentMsgID, kind string) error {
	_, err := tx.ExecContext(storeCtx(), `
		INSERT INTO message_associations(chat_jid, msg_id, parent_msg_id, kind)
		SELECT chat_jid, msg_id, ?, ? FROM messages WHERE chat_jid = ? AND msg_id = ? AND msg_id <> ?
		ON CONFLICT(chat_jid, msg_id) DO NOTHING
	`, strings.TrimSpace(parentMsgID), strings.TrimSpace(kind), strings.TrimSpace(chatJID), strings.TrimSpace(msgID), strings.TrimSpace(parentMsgID))
	return err
}

// associationColumns reads the parent and the kind per message. The kind is
// NULL from a store without the table.
func (d *DB) associationColumns() string {
	if !d.associationsEnabled {
		return "'', NULL"
	}
	return `COALESCE((SELECT a.parent_msg_id FROM message_associations a WHERE a.chat_jid = m.chat_jid AND a.msg_id = m.msg_id), ''), ` +
		`COALESCE((SELECT a.kind FROM message_associations a WHERE a.chat_jid = m.chat_jid AND a.msg_id = m.msg_id), '')`
}

// MessageAssociation returns the parent message ID and the kind for one message,
// for callers that hold a message without its list columns. The kind is nil from
// a store that does not keep it.
func (d *DB) MessageAssociation(chatJID, msgID string) (parentMsgID string, kind *string, err error) {
	if !d.associationsEnabled {
		return "", nil, nil
	}
	var found string
	err = d.sql.QueryRowContext(storeCtx(), `SELECT parent_msg_id, kind FROM message_associations WHERE chat_jid = ? AND msg_id = ?`,
		strings.TrimSpace(chatJID), strings.TrimSpace(msgID)).Scan(&parentMsgID, &found)
	if errors.Is(err, sql.ErrNoRows) {
		return "", &found, nil
	}
	if err != nil {
		return "", nil, err
	}
	return parentMsgID, &found, nil
}
