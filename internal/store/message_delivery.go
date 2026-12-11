package store

import "database/sql"

// A live copy from another device is evidence of a send, not a recipient
// receipt. Leave any stronger evidence (and its timestamp) alone on replay.
func recordLinkedDeviceSend(tx *sql.Tx, chatJID, msgID string) error {
	_, err := tx.ExecContext(storeCtx(), `
		INSERT INTO message_delivery(chat_jid, msg_id, state, ts)
		SELECT chat_jid, msg_id, 0, ts FROM messages
		WHERE chat_jid = ? AND msg_id = ? AND from_me = 1
		ON CONFLICT(chat_jid, msg_id) DO NOTHING
	`, chatJID, msgID)
	return err
}

// The receipt rows are the source evidence. Keep the furthest aggregate and
// when it was reached: a late participant must not turn blue ticks gray.
func migrateMessageDelivery(d *DB) error {
	hasMessages, err := d.tableExists("messages")
	if err != nil || !hasMessages {
		return err
	}

	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`
		CREATE TABLE IF NOT EXISTS message_delivery (
			chat_jid TEXT NOT NULL,
			msg_id TEXT NOT NULL,
			state INTEGER NOT NULL,
			ts INTEGER NOT NULL,
			PRIMARY KEY (chat_jid, msg_id),
			FOREIGN KEY (chat_jid, msg_id) REFERENCES messages(chat_jid, msg_id) ON DELETE CASCADE
		);
	`); err != nil {
		return err
	}
	const projection = `
		INSERT INTO message_delivery(chat_jid, msg_id, state, ts)
		SELECT r.chat_jid, r.msg_id,
			MIN(CASE WHEN r.status IN ('read', 'played') THEN 2 ELSE 1 END),
			CASE WHEN SUM(r.status = 'delivered') > 0 THEN MIN(r.ts) ELSE MAX(r.ts) END
		FROM message_receipts r JOIN messages m
			ON m.chat_jid = r.chat_jid AND m.msg_id = r.msg_id
		WHERE m.from_me = 1
	`
	const promote = `
		GROUP BY r.chat_jid, r.msg_id
		ON CONFLICT(chat_jid, msg_id) DO UPDATE SET state=excluded.state, ts=excluded.ts
		WHERE excluded.state > message_delivery.state;
	`
	if _, err = tx.Exec(projection + promote); err != nil {
		return err
	}
	for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
		key := "NEW"
		if op == "DELETE" {
			key = "OLD"
		}
		if _, err = tx.Exec("CREATE TRIGGER IF NOT EXISTS message_delivery_" + op + " AFTER " + op +
			" ON message_receipts BEGIN " + projection + " AND r.chat_jid = " + key + ".chat_jid AND r.msg_id = " + key + ".msg_id " + promote + " END"); err != nil {
			return err
		}
	}
	return tx.Commit()
}
