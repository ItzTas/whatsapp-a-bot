package zaporteiro

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

var (
	lenient       = protojson.UnmarshalOptions{DiscardUnknown: true}
	errClosedVote = errors.New("o gateway não conseguiu abrir o voto")
)

type delivery struct {
	*routerpb.Delivery
	message *events.Message
}

type gowaMessage struct {
	Info    types.MessageInfo `json:"info"`
	Message json.RawMessage   `json:"message"`
}

func decodeDelivery(body []byte) (*delivery, error) {
	d := &delivery{Delivery: &routerpb.Delivery{}}
	if err := lenient.Unmarshal(body, d.Delivery); err != nil {
		return nil, err
	}
	var webhook struct {
		Raw struct {
			Payload struct {
				Raw *gowaMessage `json:"raw"`
			} `json:"payload"`
		} `json:"raw"`
	}
	if err := json.Unmarshal(body, &webhook); err != nil {
		return nil, fmt.Errorf("evento do gowa: %w", err)
	}
	raw := webhook.Raw.Payload.Raw
	if raw == nil {
		return d, nil
	}
	message, err := raw.decode(d.GetEvent())
	if err != nil {
		return nil, fmt.Errorf("mensagem %s: %w", raw.Info.ID, err)
	}
	d.message = message
	return d, nil
}

func (m *gowaMessage) decode(evt *routerpb.Event) (*events.Message, error) {
	content := &waE2E.Message{}
	if len(m.Message) > 0 {
		if err := lenient.Unmarshal(m.Message, content); err != nil {
			return nil, err
		}
	}
	if vote := evt.GetPollVote(); vote != nil && content.GetPollUpdateMessage() != nil {
		opened, err := openVote(vote)
		if err != nil {
			return nil, err
		}
		content.PollUpdateMessage.Vote = opened
	}
	pointMedia(content, evt.GetMessage().GetMedia())
	pointMedia(content.GetExtendedTextMessage().GetContextInfo().GetQuotedMessage(), evt.GetMessage().GetQuotedMedia())
	return &events.Message{
		Info:       m.Info,
		Message:    content,
		RawMessage: content,
		IsEdit:     evt.GetMessageEdit() != nil,
	}, nil
}

func openVote(vote *routerpb.PollVote) (*waE2E.PollEncValue, error) {
	selected := make([][]byte, len(vote.GetOptionHashes()))
	for i, hash := range vote.GetOptionHashes() {
		option, err := base64.StdEncoding.DecodeString(hash)
		if err != nil {
			return nil, fmt.Errorf("ler o voto: %w", err)
		}
		selected[i] = option
	}
	payload, err := proto.Marshal(&waE2E.PollVoteMessage{SelectedOptions: selected})
	return &waE2E.PollEncValue{EncPayload: payload}, err
}

func (*Client) DecryptPollVote(_ context.Context, evt *events.Message) (*waE2E.PollVoteMessage, error) {
	sealed := evt.Message.GetPollUpdateMessage().GetVote()
	if sealed == nil || len(sealed.GetEncIV()) > 0 {
		return nil, errClosedVote
	}
	vote := &waE2E.PollVoteMessage{}
	return vote, proto.Unmarshal(sealed.GetEncPayload(), vote)
}

func pointMedia(msg *waE2E.Message, media *routerpb.Media) {
	if msg == nil || media.GetMediaRef() == "" {
		return
	}
	ref := proto.String(media.GetMediaRef())
	switch {
	case msg.ImageMessage != nil:
		msg.ImageMessage.DirectPath = ref
	case msg.VideoMessage != nil:
		msg.VideoMessage.DirectPath = ref
	case msg.AudioMessage != nil:
		msg.AudioMessage.DirectPath = ref
	case msg.DocumentMessage != nil:
		msg.DocumentMessage.DirectPath = ref
	case msg.StickerMessage != nil:
		msg.StickerMessage.DirectPath = ref
	}
}

func groupInfo(evt *routerpb.Event) *events.GroupInfo {
	change := evt.GetGroupChange()
	return &events.GroupInfo{
		JID:       parseJID(evt.GetChat().GetId()),
		Timestamp: evt.GetTimestamp().AsTime(),
		Join:      parseJIDs(change.GetAdded()),
		Leave:     parseJIDs(change.GetRemoved()),
		Promote:   parseJIDs(change.GetPromoted()),
		Demote:    parseJIDs(change.GetDemoted()),
	}
}

func parseJID(id string) types.JID {
	jid, err := types.ParseJID(id)
	if err != nil {
		return types.EmptyJID
	}
	return jid
}

func parseJIDs(ids []string) []types.JID {
	jids := make([]types.JID, 0, len(ids))
	for _, id := range ids {
		if jid := parseJID(id); !jid.IsEmpty() {
			jids = append(jids, jid)
		}
	}
	return jids
}
