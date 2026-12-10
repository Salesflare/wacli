package store

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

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
