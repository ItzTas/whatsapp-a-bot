package zaporteiro

import (
	"context"
	"errors"
	"time"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const pinRetryWait = time.Second

var errUnknownContent = errors.New("o zaporteiro não sabe mandar esse tipo de mensagem")

func (c *Client) SendMessage(ctx context.Context, to types.JID, message *waE2E.Message, _ ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
	command, err := c.sendCommand(ctx, chatOf(to), message)
	if err != nil {
		return whatsmeow.SendResponse{}, err
	}
	result, err := c.run(ctx, command)
	if command.GetPinMessage() != nil && errors.Is(err, whatsmeow.ErrServerReturnedError) {
		time.Sleep(pinRetryWait)
		result, err = c.run(ctx, command)
	}
	if err != nil {
		return whatsmeow.SendResponse{}, err
	}
	return sent(result), nil
}

func (c *Client) SendChatPresence(ctx context.Context, jid types.JID, state types.ChatPresence, _ types.ChatPresenceMedia) error {
	states := map[types.ChatPresence]routerpb.PresenceState{
		types.ChatPresenceComposing: routerpb.PresenceState_PRESENCE_STATE_COMPOSING,
		types.ChatPresencePaused:    routerpb.PresenceState_PRESENCE_STATE_PAUSED,
	}
	_, err := c.run(ctx, &routerpb.Command{Kind: &routerpb.Command_SetPresence{
		SetPresence: &routerpb.SetPresence{Chat: chatOf(jid), State: states[state]},
	}})
	return err
}

func chatOf(jid types.JID) *routerpb.Chat {
	return &routerpb.Chat{Id: jid.ToNonAD().String()}
}

func (c *Client) sendCommand(ctx context.Context, chat *routerpb.Chat, message *waE2E.Message) (*routerpb.Command, error) {
	if media, found := outgoingMedia(message); found {
		command, err := c.sendMedia(ctx, chat, media)
		return &routerpb.Command{Kind: &routerpb.Command_SendMedia{SendMedia: command}}, err
	}
	revoked := message.GetProtocolMessage()
	switch {
	case message.Conversation != nil:
		return c.sendText(ctx, chat, message.GetConversation(), nil), nil
	case message.ExtendedTextMessage != nil:
		return c.sendText(ctx, chat, message.GetExtendedTextMessage().GetText(), message.GetExtendedTextMessage().GetContextInfo()), nil
	case message.PollCreationMessage != nil:
		return sendPoll(chat, message.GetPollCreationMessage()), nil
	case message.ReactionMessage != nil:
		return sendReaction(chat, message.GetReactionMessage()), nil
	case message.PinInChatMessage != nil:
		return pinMessage(chat, message), nil
	case message.EditedMessage != nil:
		return c.editMessage(ctx, chat, message.GetEditedMessage().GetMessage().GetProtocolMessage()), nil
	case revoked != nil && revoked.GetType() == waE2E.ProtocolMessage_REVOKE:
		return deleteMessage(chat, revoked.GetKey()), nil
	}
	return nil, errUnknownContent
}

func (c *Client) sendText(ctx context.Context, chat *routerpb.Chat, text string, info *waE2E.ContextInfo) *routerpb.Command {
	quoted, author := quote(info)
	tagged, mentions := c.tagByPhone(ctx, text, info)
	return &routerpb.Command{Kind: &routerpb.Command_SendText{SendText: &routerpb.SendText{
		Chat:            chat,
		Text:            tagged,
		QuotedMessageId: quoted,
		QuotedSenderId:  author,
		Mentions:        mentions,
	}}}
}

func quote(info *waE2E.ContextInfo) (message, author string) {
	if info.GetStanzaID() == "" || info.GetParticipant() == "" {
		return "", ""
	}
	return info.GetStanzaID(), parseJID(info.GetParticipant()).ToNonAD().String()
}

func sendPoll(chat *routerpb.Chat, poll *waE2E.PollCreationMessage) *routerpb.Command {
	options := make([]string, len(poll.GetOptions()))
	for i, option := range poll.GetOptions() {
		options[i] = option.GetOptionName()
	}
	return &routerpb.Command{Kind: &routerpb.Command_SendPoll{SendPoll: &routerpb.SendPoll{
		Chat:       chat,
		Question:   poll.GetName(),
		Options:    options,
		MaxAnswers: poll.GetSelectableOptionsCount(),
	}}}
}

func sendReaction(chat *routerpb.Chat, reaction *waE2E.ReactionMessage) *routerpb.Command {
	target := reaction.GetKey()
	return &routerpb.Command{Kind: &routerpb.Command_SendReaction{SendReaction: &routerpb.SendReaction{
		Chat:            chat,
		TargetMessageId: target.GetID(),
		TargetSenderId:  target.GetParticipant(),
		TargetFromMe:    target.GetFromMe(),
		Emoji:           reaction.GetText(),
	}}}
}

func pinMessage(chat *routerpb.Chat, message *waE2E.Message) *routerpb.Command {
	target := message.GetPinInChatMessage().GetKey()
	return &routerpb.Command{Kind: &routerpb.Command_PinMessage{PinMessage: &routerpb.PinMessage{
		Chat:            chat,
		TargetMessageId: target.GetID(),
		TargetSenderId:  target.GetParticipant(),
		TargetFromMe:    target.GetFromMe(),
		Seconds:         message.GetMessageContextInfo().GetMessageAddOnDurationInSecs(),
	}}}
}

func (c *Client) editMessage(ctx context.Context, chat *routerpb.Chat, edit *waE2E.ProtocolMessage) *routerpb.Command {
	text, info := edit.GetEditedMessage().GetConversation(), (*waE2E.ContextInfo)(nil)
	if extended := edit.GetEditedMessage().GetExtendedTextMessage(); extended != nil {
		text, info = extended.GetText(), extended.GetContextInfo()
	}
	tagged, mentions := c.tagByPhone(ctx, text, info)
	return &routerpb.Command{Kind: &routerpb.Command_EditMessage{EditMessage: &routerpb.EditMessage{
		Chat:            chat,
		TargetMessageId: edit.GetKey().GetID(),
		Text:            tagged,
		Mentions:        mentions,
	}}}
}

func deleteMessage(chat *routerpb.Chat, target *waCommon.MessageKey) *routerpb.Command {
	return &routerpb.Command{Kind: &routerpb.Command_DeleteMessage{DeleteMessage: &routerpb.DeleteMessage{
		Chat:            chat,
		TargetMessageId: target.GetID(),
		TargetSenderId:  target.GetParticipant(),
		TargetFromMe:    target.GetFromMe(),
	}}}
}

func sent(result *routerpb.CommandResult) whatsmeow.SendResponse {
	id, at := result.GetSendPoll().GetMessageId(), (*timestamppb.Timestamp)(nil)
	if text := result.GetSendText(); text != nil {
		id, at = text.GetMessageId(), text.GetTimestamp()
	}
	if media := result.GetSendMedia(); media != nil {
		id, at = media.GetMessageId(), media.GetTimestamp()
	}
	if at == nil {
		return whatsmeow.SendResponse{ID: id, Timestamp: time.Now()}
	}
	return whatsmeow.SendResponse{ID: id, Timestamp: at.AsTime()}
}
