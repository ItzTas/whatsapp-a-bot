package zaporteiro

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"golang.org/x/sync/errgroup"
)

const (
	identityRetry = 5 * time.Second
	maxLookups    = 4
)

var (
	errUnknownLID = errors.New("o gateway ainda não sabe o LID da conta")
	errNoNumber   = errors.New("banco novo: falta o BOT_NUMERO com o número da conta do bot")
)

func (c *Client) GetUserInfo(ctx context.Context, jids []types.JID) (map[types.JID]types.UserInfo, error) {
	var mu sync.Mutex
	people := make(map[types.JID]types.UserInfo, len(jids))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(maxLookups)
	for _, jid := range jids {
		g.Go(func() error {
			info, err := c.userInfo(gctx, jid)
			mu.Lock()
			defer mu.Unlock()
			people[jid] = info
			return err
		})
	}
	return people, g.Wait()
}

func (c *Client) userInfo(ctx context.Context, jid types.JID) (types.UserInfo, error) {
	result, err := c.run(ctx, &routerpb.Command{Kind: &routerpb.Command_GetUserInfo{
		GetUserInfo: &routerpb.GetUserInfo{Chat: chatOf(jid)},
	}})
	info := result.GetGetUserInfo()
	return types.UserInfo{Status: info.GetStatus(), LID: participant(info.GetSender()).LID}, err
}

func (c *Client) GetProfilePictureInfo(ctx context.Context, jid types.JID, _ *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
	result, err := c.run(ctx, &routerpb.Command{Kind: &routerpb.Command_GetAvatar{
		GetAvatar: &routerpb.GetAvatar{Chat: chatOf(jid)},
	}})
	if errors.Is(err, whatsmeow.ErrServerReturnedError) {
		return nil, errors.Join(whatsmeow.ErrProfilePictureNotSet, err)
	}
	if err != nil {
		return nil, err
	}
	return &types.ProfilePictureInfo{URL: result.GetGetAvatar().GetUrl()}, nil
}

func (c *Client) Identity(ctx context.Context) (jid, lid types.JID, err error) {
	if c.number == "" {
		return types.EmptyJID, types.EmptyJID, errNoNumber
	}
	jid = types.NewJID(c.number, types.DefaultUserServer)
	for {
		info, err := c.userInfo(ctx, jid)
		if err == nil && !info.LID.IsEmpty() {
			return jid, info.LID, nil
		}
		if err == nil {
			err = errUnknownLID
		}
		c.log.Warnf("descobrir o LID da conta, tento de novo em %s: %v", identityRetry, err)
		select {
		case <-ctx.Done():
			return types.EmptyJID, types.EmptyJID, errors.Join(ctx.Err(), err)
		case <-time.After(identityRetry):
		}
	}
}
