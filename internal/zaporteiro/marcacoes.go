package zaporteiro

import (
	"context"
	"strings"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"

	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/core"
)

func (c *Client) tagByPhone(ctx context.Context, text string, info *waE2E.ContextInfo) (tagged string, mentions []string) {
	phones := map[string]string{}
	for _, id := range info.GetMentionedJID() {
		person := parseJID(id).ToNonAD()
		if person.Server != types.DefaultUserServer && person.Server != types.HiddenUserServer {
			continue
		}
		phone := c.phoneOf(ctx, person)
		phones[person.User] = phone.User
		mentions = append(mentions, phone.String())
	}
	tagged = core.MentionTagPattern.ReplaceAllStringFunc(text, func(tag string) string {
		phone, found := phones[strings.TrimPrefix(tag, "@")]
		if !found {
			return tag
		}
		return "@" + phone
	})
	return tagged, mentions
}

func (c *Client) phoneOf(ctx context.Context, person types.JID) types.JID {
	if person.Server != types.HiddenUserServer {
		return person
	}
	phone, err := c.lids.GetPNForLID(ctx, person)
	if err != nil {
		c.log.Errorf("procurar o número de %s: %v", person, err)
	}
	if phone.IsEmpty() {
		return person
	}
	return phone.ToNonAD()
}
