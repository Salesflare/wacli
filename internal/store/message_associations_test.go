package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestMessageAssociationSurvivesReplayAndIdentityMigration(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "wacli.db"))
	defer db.Close()
	const lid, pn = "1234000001@lid", "15550100123@s.whatsapp.net"
	at := time.Unix(1796904000, 0)
	if err := db.UpsertChat(lid, "dm", "Sam", at); err != nil {
		t.Fatal(err)
	}
	put := func(id, parent, kind string) {
		t.Helper()
		if err := db.UpsertMessage(UpsertMessageParams{ChatJID: lid, MsgID: id, SenderJID: lid, Timestamp: at, MediaType: "image", ParentMsgID: parent, Association: kind}); err != nil {
			t.Fatal(err)
		}
	}
	put("normal", "", "")
	put("sharp", "normal", "HD_IMAGE_DUAL_UPLOAD")
	put("sharp", "", "") // a replay without it keeps what is known
	put("self", "self", "HD_IMAGE_DUAL_UPLOAD")
	check := func(db *DB, chat string) {
		t.Helper()
		msgs, err := db.ListMessages(ListMessagesParams{ChatJID: chat, Limit: 10})
		if err != nil || len(msgs) != 3 {
			t.Fatalf("list %s: %d messages, %v", chat, len(msgs), err)
		}
		for _, m := range msgs {
			parent, kind := "", ""
			if m.MsgID == "sharp" {
				parent, kind = "normal", "HD_IMAGE_DUAL_UPLOAD"
			}
			gotParent, gotKind, err := db.MessageAssociation(chat, m.MsgID)
			if err != nil || m.AssociationType == nil || gotKind == nil {
				t.Fatalf("%s: association missing: list %v, one %v, %v", m.MsgID, m.AssociationType, gotKind, err)
			}
			if m.ParentMsgID != parent || *m.AssociationType != kind || gotParent != parent || *gotKind != kind {
				t.Errorf("%s: list (%q, %q), one (%q, %q), want (%q, %q)", m.MsgID, m.ParentMsgID, *m.AssociationType, gotParent, *gotKind, parent, kind)
			}
		}
	}
	check(db, lid)
	if err := db.MigrateLIDToPN(lid, pn); err != nil {
		t.Fatal(err)
	}
	check(db, pn)
}

func TestOlderStoreReadsWithoutAssociations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wacli.db")
	legacy := mustOpen(t, path)
	const chat = "15550100123@s.whatsapp.net"
	seedOutgoing(t, legacy, chat, "photo", time.Unix(1796904000, 0))
	if _, err := legacy.sql.Exec(`DROP TABLE message_associations; DELETE FROM schema_migrations WHERE version = 35`); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := db.ListMessages(ListMessagesParams{ChatJID: chat, Limit: 10})
	if err != nil || len(msgs) != 1 || msgs[0].ParentMsgID != "" || msgs[0].AssociationType != nil {
		t.Fatalf("older store: %+v, %v", msgs, err)
	}
	if _, kind, err := db.MessageAssociation(chat, "photo"); err != nil || kind != nil {
		t.Fatalf("older store, one message: %v, %v", kind, err)
	}
	_ = db.Close()
	upgraded := mustOpen(t, path)
	defer upgraded.Close()
	if !upgraded.hasTable("message_associations") {
		t.Fatal("opening for writing did not add the table")
	}
}
