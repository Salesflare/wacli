package app

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestFollowStoresLinkedDeviceDelivery(t *testing.T) {
	h := newRetrievalCLI(t, newTestApp(t))
	pn := types.NewJID("15550100123", types.DefaultUserServer)
	lid := types.NewJID("1234000001", types.HiddenUserServer)
	at := time.Unix(1796904000, 0)
	const id = "linked-device-message"

	for _, tc := range []struct {
		name                         string
		destination, delivered, read types.JID
		alternate                    types.JID
		learnMapping                 bool
	}{
		{name: "PN message, LID receipt with alternate PN", destination: pn, delivered: lid, read: pn, alternate: pn},
		{name: "LID message, PN receipt after mapping learned", destination: lid, delivered: pn, read: lid, learnMapping: true},
		{name: "unmapped LID message and receipts", destination: lid, delivered: lid, read: lid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, f := newTestApp(t), newFakeWA()
			a.wa = f
			reader := &retrievalCLI{t: t, bin: h.bin}
			db, err := sql.Open("sqlite3", "file:"+filepath.Join(a.StoreDir(), "wacli.db")+"?mode=ro")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			own, err := types.ParseJID(f.LinkedJID())
			if err != nil {
				t.Fatal(err)
			}
			assertState := func(state int, ts time.Time, delivered, read int, status string) {
				t.Helper()
				var got int
				var gotTS int64
				if err := db.QueryRow(`SELECT state, ts FROM message_delivery WHERE chat_jid=? AND msg_id=?`, tc.destination.String(), id).Scan(&got, &gotTS); err != nil || got != state || gotTS != ts.Unix() {
					t.Errorf("message_delivery = (%d, %d, %v), want (%d, %d)", got, gotTS, err, state, ts.Unix())
				}
				var count int
				var recipient, kind string
				if err := db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(recipient_jid), ''), COALESCE(MAX(status), '') FROM message_receipts WHERE msg_id=?`, id).Scan(&count, &recipient, &kind); err != nil || count != delivered || kind != status || (delivered > 0 && recipient != tc.destination.String()) {
					t.Errorf("message_receipts = (%d, %q, %q, %v), want %d %q receipt(s) for this chat", count, recipient, kind, err, delivered, status)
				}
				data := reader.run(a.StoreDir(), "", "messages", "list")
				rows, _ := data["messages"].([]any)
				if len(rows) != 1 {
					t.Fatalf("messages list returned %d rows, want 1", len(rows))
				}
				m := rows[0].(map[string]any)
				if m["ChatJID"] != tc.destination.String() || m["MsgID"] != id || m["FromMe"] != true || m["DeliveredTo"] != float64(delivered) || m["ReadBy"] != float64(read) {
					t.Errorf("messages list: chat=%v id=%v from_me=%v delivered=%v read=%v", m["ChatJID"], m["MsgID"], m["FromMe"], m["DeliveredTo"], m["ReadBy"])
				}
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if _, err := a.Sync(ctx, SyncOptions{
				Mode: SyncModeFollow, PresenceMode: SyncPresenceModeQuiet, MaxDBSizeBytes: 2_000_000_000, MaxReconnect: 10 * time.Minute,
				AfterConnect: func(context.Context) error {
					message := &events.Message{
						Info: types.MessageInfo{
							MessageSource: types.MessageSource{Chat: own, Sender: own, IsFromMe: true},
							ID:            id, Timestamp: at, DeviceSentMeta: &types.DeviceSentMeta{DestinationJID: tc.destination.String()},
						},
						Message: &waE2E.Message{Conversation: proto.String("outgoing fixture")},
					}
					f.emit(message)
					assertState(0, at, 0, 0, "")
					if tc.learnMapping {
						f.mu.Lock()
						f.lids[lid] = pn
						f.mu.Unlock()
					}
					// This is the phone's read of an incoming message, not a recipient report.
					f.emit(&events.Receipt{MessageSource: types.MessageSource{Chat: tc.destination, Sender: own, IsFromMe: true},
						MessageIDs: []types.MessageID{id}, Timestamp: at.Add(time.Second), Type: types.ReceiptTypeRead})
					assertState(0, at, 0, 0, "")
					emitReceipt := func(chat, alt types.JID, device uint16, offset time.Duration, kind types.ReceiptType) {
						sender := chat
						sender.Device = device
						if !alt.IsEmpty() {
							alt.Device = device
						}
						f.emit(&events.Receipt{MessageSource: types.MessageSource{Chat: chat, Sender: sender, SenderAlt: alt},
							MessageSender: own, MessageIDs: []types.MessageID{id}, Timestamp: at.Add(offset), Type: kind})
					}
					emitReceipt(types.NewJID("15550100456", types.DefaultUserServer), types.EmptyJID, 1, time.Second, types.ReceiptTypeRead)
					assertState(0, at, 0, 0, "")
					emitReceipt(tc.delivered, tc.alternate, 1, time.Minute, types.ReceiptTypeDelivered)
					assertState(1, at.Add(time.Minute), 1, 0, "delivered")
					emitReceipt(tc.read, types.EmptyJID, 2, 2*time.Minute, types.ReceiptTypeRead)
					emitReceipt(tc.delivered, tc.alternate, 3, 3*time.Minute, types.ReceiptTypeDelivered)
					assertState(2, at.Add(2*time.Minute), 1, 1, "read")
					if !tc.learnMapping {
						f.emit(message)
						assertState(2, at.Add(2*time.Minute), 1, 1, "read")
					}
					cancel()
					return nil
				},
			}); err != nil {
				t.Fatal(err)
			}
			assertPresenceCalls(t, f)
		})
	}
}
