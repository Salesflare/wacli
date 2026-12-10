package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenMigratesOutgoingMessageDelivery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wacli.db")
	legacy := mustOpen(t, path)
	defer legacy.Close()

	// Restore the schema immediately before migration 034, then add receipts
	// while no delivery projection is present.
	if _, err := legacy.sql.Exec(`
		DROP TRIGGER message_delivery_INSERT;
		DROP TRIGGER message_delivery_UPDATE;
		DROP TRIGGER message_delivery_DELETE;
		DROP TABLE message_delivery;
		DELETE FROM schema_migrations WHERE version = 34;
	`); err != nil {
		t.Fatalf("prepare pre-delivery schema: %v", err)
	}

	const chat = "123@g.us"
	start := time.Unix(1796904000, 0)
	seedOutgoing(t, legacy, chat, "delivered-msg", start)
	seedOutgoing(t, legacy, chat, "read-msg", start)
	receipt := func(db *DB, id, recipient, status string, offset time.Duration) {
		t.Helper()
		if err := db.UpsertMessageReceipt(chat, id, recipient, status, start.Add(offset)); err != nil {
			t.Fatalf("record %s receipt for %s: %v", status, id, err)
		}
	}
	receipt(legacy, "delivered-msg", "101@s.whatsapp.net", "delivered", time.Minute)
	receipt(legacy, "read-msg", "101@s.whatsapp.net", "read", 2*time.Minute)
	if err := legacy.Close(); err != nil {
		t.Fatalf("close pre-delivery store: %v", err)
	}

	db := mustOpen(t, path)
	defer db.Close()
	state := func(id string, want int, offset time.Duration) {
		t.Helper()
		var got int
		var ts int64
		wantTS := start.Add(offset).Unix()
		err := db.sql.QueryRow(`SELECT state, ts FROM message_delivery WHERE chat_jid = ? AND msg_id = ?`, chat, id).Scan(&got, &ts)
		if err != nil || got != want || ts != wantTS {
			t.Fatalf("%s: got (%d, %d, %v), want (%d, %d)", id, got, ts, err, want, wantTS)
		}
	}
	state("delivered-msg", 1, time.Minute)
	state("read-msg", 2, 2*time.Minute)

	receipt(db, "delivered-msg", "101@s.whatsapp.net", "read", 3*time.Minute)
	state("delivered-msg", 2, 3*time.Minute)
	receipt(db, "read-msg", "102@s.whatsapp.net", "delivered", 4*time.Minute)
	state("read-msg", 2, 2*time.Minute)
	if counts, err := db.MessageReceipts(chat, "read-msg"); err != nil || counts.Delivered != 2 || counts.Read != 1 {
		t.Fatalf("receipt counts after late delivery = %+v, err = %v; want two deliveries and one read", counts, err)
	}
}

func TestMessageDeliveryKeepsFurthestKnownState(t *testing.T) {
	db := mustOpen(t, t.TempDir()+"/wacli.db")
	defer db.Close()
	chat, id := "123@g.us", "message-1"
	start := time.Unix(1796904000, 0)
	seedOutgoing(t, db, chat, id, start)
	state := func(want int, offset time.Duration) {
		t.Helper()
		var got int
		var ts int64
		err := db.sql.QueryRow("SELECT state,ts FROM message_delivery WHERE chat_jid=? AND msg_id=?", chat, id).Scan(&got, &ts)
		if want == 0 && errors.Is(err, sql.ErrNoRows) {
			return
		}
		if err != nil || got != want || ts != start.Add(offset).Unix() {
			t.Fatalf("got (%d, %d, %v), want (%d, %d)", got, ts, err, want, start.Add(offset).Unix())
		}
	}
	receipt := func(who, status string, mins time.Duration) {
		t.Helper()
		if err := db.UpsertMessageReceipt(chat, id, who+"@s.whatsapp.net", status, start.Add(mins*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	state(0, 0)
	receipt("101", "delivered", 1)
	state(1, time.Minute)
	receipt("102", "delivered", 2)
	receipt("101", "read", 3)
	state(1, time.Minute)
	receipt("102", "played", 4)
	state(2, 4*time.Minute)
	receipt("102", "delivered", 5)
	receipt("103", "delivered", 6)
	state(2, 4*time.Minute)
	if _, err := db.sql.Exec("DELETE FROM messages WHERE chat_jid=? AND msg_id=?", chat, id); err != nil {
		t.Fatal(err)
	}
	state(0, 0)
}
