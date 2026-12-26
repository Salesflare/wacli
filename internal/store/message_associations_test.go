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
	if _, err := legacy.sql.Exec(`DROP TRIGGER message_associations_purged; DROP TABLE message_associations; DELETE FROM schema_migrations WHERE version = 35`); err != nil {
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

func TestMessageAssociationFollowsPurgeReplayAndContext(t *testing.T) {
	db := mustOpen(t, filepath.Join(t.TempDir(), "wacli.db"))
	defer db.Close()
	const lid, pn, kind = "1234000001@lid", "15550100123@s.whatsapp.net", "HD_IMAGE_DUAL_UPLOAD"
	at := time.Unix(1796904000, 0)
	put := func(chat, id, parent string) {
		t.Helper()
		p := UpsertMessageParams{ChatJID: chat, MsgID: id, SenderJID: chat, Timestamp: at, MediaType: "image"}
		if parent != "" {
			p.ParentMsgID, p.Association = parent, kind
		}
		if err := db.UpsertMessage(p); err != nil {
			t.Fatal(err)
		}
	}
	has := func(chat, id, want string) {
		t.Helper()
		if got, _, err := db.MessageAssociation(chat, id); err != nil || got != want {
			t.Fatalf("%s %s: parent %q, %v, want %q", chat, id, got, err, want)
		}
	}
	for _, chat := range []string{lid, pn} {
		if err := db.UpsertChat(chat, "dm", "Sam", at); err != nil {
			t.Fatal(err)
		}
		put(chat, "normal", "")
		put(chat, "sharp", "")
	}

	// a replay that brings the link is a change of the stored message
	start, err := db.MessageChanges("", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	put(pn, "sharp", "normal")
	page, err := db.MessageChanges(start.NextCheckpoint, false, 10)
	if err != nil || len(page.Changes) != 1 || page.Changes[0].MsgID != "sharp" {
		t.Fatalf("changes after the link came: %+v, %v", page.Changes, err)
	}
	msgs, err := db.MessageContext(pn, "sharp", 1, 0)
	if err != nil || len(msgs) != 2 || msgs[1].ParentMsgID != "normal" || msgs[1].AssociationType == nil || *msgs[1].AssociationType != kind {
		t.Fatalf("context: %+v, %v", msgs, err)
	}

	// purged: the link goes, and neither a replay nor the chat's other identity brings it back
	if err := db.MarkMessageRevoked(pn, "sharp"); err != nil {
		t.Fatal(err)
	}
	if err := db.PurgeMessage(pn, "sharp"); err != nil {
		t.Fatal(err)
	}
	has(pn, "sharp", "")
	put(pn, "sharp", "normal")
	has(pn, "sharp", "")

	// a deleted message gets no link, and so no change that reads as it being back
	put(pn, "gone", "")
	if err := db.MarkMessageRevoked(pn, "gone"); err != nil {
		t.Fatal(err)
	}
	if start, err = db.MessageChanges("", true, 1); err != nil {
		t.Fatal(err)
	}
	put(pn, "gone", "normal")
	has(pn, "gone", "")
	if page, err = db.MessageChanges(start.NextCheckpoint, false, 10); err != nil || len(page.Changes) != 0 {
		t.Fatalf("changes for a deleted message: %+v, %v", page.Changes, err)
	}
	put(lid, "sharp", "normal")
	if _, err := db.sql.Exec(`DELETE FROM messages WHERE chat_jid = ? AND msg_id = 'sharp'`, pn); err != nil {
		t.Fatal(err)
	}
	if err := db.MigrateLIDToPN(lid, pn); err != nil {
		t.Fatal(err)
	}
	has(pn, "sharp", "")
}
