package zaporteiro

import (
	"slices"
	"testing"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestTagsUseTheSameIDAsTheirMentions(t *testing.T) {
	info := &waE2E.ContextInfo{MentionedJID: []string{"100000000000000:3@lid", bobPhone.String(), strangerLID.String(), "13135550002@bot"}}
	written := "@100000000000000 (Ali) @5500000000001 @100000000000009 @13135550002 @1000000000000001"
	tagged := "@5500000000000 (Ali) @5500000000001 @100000000000009 @13135550002 @1000000000000001"
	mentioned := []string{alicePhone.String(), bobPhone.String(), strangerLID.String()}

	router, client := newRouter(t)
	router.store.pairs[aliceLID] = alicePhone
	uploaded, err := client.Upload(t.Context(), []byte("foto"), whatsmeow.MediaImage)
	if err != nil {
		t.Fatal(err)
	}
	text := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: &written, ContextInfo: info}}
	builder := whatsmeow.NewClient(newMemoryStore().client().Store, nil)
	for _, content := range []*waE2E.Message{
		text,
		{ImageMessage: &waE2E.ImageMessage{Caption: &written, ContextInfo: info, DirectPath: proto.String(uploaded.DirectPath)}},
		builder.BuildEdit(testGroup, "ALVO", text),
	} {
		if _, err := client.SendMessage(t.Context(), testGroup, content); err != nil {
			t.Fatal(err)
		}
	}

	sentText, sentMedia, sentEdit := router.calls[0].GetSendText(), router.calls[1].GetSendMedia(), router.calls[2].GetEditMessage()
	for kind, got := range map[string]struct {
		text     string
		mentions []string
	}{
		"texto":   {sentText.GetText(), sentText.GetMentions()},
		"legenda": {sentMedia.GetCaption(), sentMedia.GetMentions()},
		"edição":  {sentEdit.GetText(), sentEdit.GetMentions()},
	} {
		if got.text != tagged || !slices.Equal(got.mentions, mentioned) {
			t.Errorf("%s = %q com %v", kind, got.text, got.mentions)
		}
	}
}
