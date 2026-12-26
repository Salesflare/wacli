package app

import (
	"context"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestFollowListsTheSharpCopyWithItsParent(t *testing.T) {
	a, f := newTestApp(t), newFakeWA()
	a.wa = f
	reader := newRetrievalCLI(t, a)
	chat := types.NewJID("15550100123", types.DefaultUserServer)
	at := time.Unix(1796904000, 0)
	photo := func(size uint64) *waE2E.Message {
		return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("The garden"), Mimetype: proto.String("image/jpeg"), FileLength: proto.Uint64(size)}}
	}
	sharp := &waE2E.Message{
		AssociatedChildMessage: &waE2E.FutureProofMessage{Message: photo(1_300_000)},
		MessageContextInfo: &waE2E.MessageContextInfo{MessageAssociation: &waE2E.MessageAssociation{
			AssociationType: waE2E.MessageAssociation_HD_IMAGE_DUAL_UPLOAD.Enum(), ParentMessageKey: &waCommon.MessageKey{ID: proto.String("normal")}}},
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := a.Sync(ctx, SyncOptions{Mode: SyncModeFollow, PresenceMode: SyncPresenceModeQuiet, AfterConnect: func(context.Context) error {
		for i, one := range []struct {
			id string
			m  *waE2E.Message
		}{{"normal", photo(63_000)}, {"sharp", sharp}} {
			f.emit(&events.Message{Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: chat, Sender: chat}, ID: one.id, Timestamp: at.Add(time.Duration(i) * time.Second)}, Message: one.m})
		}
		cancel()
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	rows, _ := reader.run(a.StoreDir(), "", "messages", "list")["messages"].([]any)
	if len(rows) != 2 {
		t.Fatalf("messages list returned %d rows, want 2", len(rows))
	}
	for _, row := range rows {
		m := row.(map[string]any)
		if m["MsgID"] == "sharp" && (m["ParentMsgID"] != "normal" || m["AssociationType"] != "HD_IMAGE_DUAL_UPLOAD") {
			t.Errorf("sharp copy: parent=%v association=%v", m["ParentMsgID"], m["AssociationType"])
		}
		if _, has := m["ParentMsgID"]; has != (m["MsgID"] == "sharp") {
			t.Errorf("%v: ParentMsgID present = %v", m["MsgID"], has)
		}
	}
}
