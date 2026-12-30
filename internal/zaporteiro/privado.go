package zaporteiro

import (
	"context"
	"net/http"
	"time"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow/types"
)

const sessionsPath = "/direct-sessions/"

func (c *Client) OpenPrivate(ctx context.Context, session string, group types.JID, people []types.JID, length time.Duration) error {
	if err := c.ClosePrivate(ctx, session); err != nil {
		return err
	}
	ids := make([]string, len(people))
	for i, person := range people {
		ids[i] = person.ToNonAD().String()
	}
	wanted := &routerpb.OpenDirectSession{
		GroupId:        group.ToNonAD().String(),
		ParticipantIds: ids,
		Seconds:        uint32(length / time.Second),
	}
	return c.call(ctx, http.MethodPut, sessionsPath+session, wanted, &routerpb.OpenDirectSession_Result{})
}

func (c *Client) ClosePrivate(ctx context.Context, session string) error {
	return c.call(ctx, http.MethodDelete, sessionsPath+session, nil, nil)
}
