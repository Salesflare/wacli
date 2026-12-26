package wa

import (
	"testing"

	waProto "go.mau.fi/whatsmeow/binary/proto"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestMessageAssociationAtEveryLevel(t *testing.T) {
	info := func(kind waE2E.MessageAssociation_AssociationType) *waE2E.MessageContextInfo {
		return &waE2E.MessageContextInfo{MessageAssociation: &waE2E.MessageAssociation{
			AssociationType: kind.Enum(), ParentMessageKey: &waCommon.MessageKey{ID: proto.String("PARENT")}}}
	}
	image := func() *waProto.Message {
		return &waProto.Message{ImageMessage: &waProto.ImageMessage{Caption: proto.String("a view")}}
	}
	child := func(m *waProto.Message) *waProto.Message {
		return &waProto.Message{AssociatedChildMessage: &waE2E.FutureProofMessage{Message: m}}
	}
	hd, album := waE2E.MessageAssociation_HD_IMAGE_DUAL_UPLOAD, waE2E.MessageAssociation_MEDIA_ALBUM
	bare := image()
	bare.MessageContextInfo = info(album)
	inside := image()
	inside.MessageContextInfo = info(hd)
	outside := child(image())
	outside.MessageContextInfo = info(hd)
	other := image()
	other.MessageContextInfo = info(waE2E.MessageAssociation_HD_VIDEO_DUAL_UPLOAD)
	noParent := image()
	noParent.MessageContextInfo = &waE2E.MessageContextInfo{MessageAssociation: &waE2E.MessageAssociation{AssociationType: hd.Enum()}}
	for name, tc := range map[string]struct {
		m            *waProto.Message
		parent, kind string
	}{
		"album photo":        {bare, "PARENT", "MEDIA_ALBUM"},
		"inside the wrapper": {child(inside), "PARENT", "HD_IMAGE_DUAL_UPLOAD"},
		"on the wrapper":     {outside, "PARENT", "HD_IMAGE_DUAL_UPLOAD"},
		"from the phone":     {&waProto.Message{DeviceSentMessage: &waE2E.DeviceSentMessage{Message: child(other)}}, "PARENT", "HD_VIDEO_DUAL_UPLOAD"},
		"no parent named":    {noParent, "", ""},
		"a photo of its own": {image(), "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			for _, pm := range []ParsedMessage{ParseLiveMessage(liveEvent(tc.m)), ParseHistoryMessage("15555550123@s.whatsapp.net", &waProto.WebMessageInfo{Message: tc.m})} {
				if pm.ParentMsgID != tc.parent || pm.Association != tc.kind || pm.Media == nil {
					t.Errorf("got (%q, %q), media %v, want (%q, %q)", pm.ParentMsgID, pm.Association, pm.Media != nil, tc.parent, tc.kind)
				}
			}
		})
	}
}
