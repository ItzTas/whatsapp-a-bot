package moderation

import (
	"context"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"

	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/core"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/core/coretest"
)

type pinNetwork struct {
	core.Network
	err error
}

func (n *pinNetwork) SendMessage(context.Context, types.JID, *waE2E.Message, ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
	return whatsmeow.SendResponse{}, n.err
}

func TestAPinIsForgottenOnlyAfterRepeatedRefusals(t *testing.T) {
	account := types.NewJID("5511900000000", types.DefaultUserServer)
	client := whatsmeow.NewClient(&store.Device{ID: &account}, waLog.Noop)
	network := &pinNetwork{}
	messages := coretest.MessageStore(t)
	b := New(core.New(client, network, nil, messages, nil))
	now := time.Now()
	forever := pin{chat: types.NewJID("120363000000000001", types.GroupServer), id: "FIXADA", sender: account, renew: now}
	if err := b.pins.save(t.Context(), forever); err != nil {
		t.Fatal(err)
	}
	refresh := func(err error) {
		t.Helper()
		network.err = err
		due, dueErr := b.pins.due(t.Context(), now)
		if dueErr != nil || len(due) != 1 {
			t.Fatalf("pra refixar = %+v, %v", due, dueErr)
		}
		_ = b.refreshPin(t.Context(), due[0], now)
	}

	for range pinMaxRefusals - 1 {
		refresh(whatsmeow.ErrServerReturnedError)
		now = now.Add(pinRetry)
	}
	refresh(nil)
	now = now.Add(30 * 24 * time.Hour)
	for range pinMaxRefusals {
		refresh(whatsmeow.ErrServerReturnedError)
		now = now.Add(pinRetry)
	}
	if left, err := b.pins.due(t.Context(), now); err != nil || len(left) != 0 {
		t.Errorf("depois das recusas sobrou %+v, %v", left, err)
	}
}
