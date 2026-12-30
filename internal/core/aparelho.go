package core

import (
	"context"
	"fmt"

	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
)

type Identify func(ctx context.Context) (jid, lid types.JID, err error)

func OfflineDevice(ctx context.Context, container *sqlstore.Container, identify Identify) (*store.Device, error) {
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		return nil, fmt.Errorf("ler aparelho: %w", err)
	}
	if device.ID != nil {
		return device, nil
	}
	jid, lid, err := identify(ctx)
	if err != nil {
		return nil, fmt.Errorf("descobrir a conta do bot: %w", err)
	}
	device.ID = &jid
	device.LID = lid
	device.Account = &waAdv.ADVSignedDeviceIdentity{
		Details:             []byte{},
		AccountSignature:    make([]byte, 64),
		AccountSignatureKey: make([]byte, 32),
		DeviceSignature:     make([]byte, 64),
	}
	if err := device.Save(ctx); err != nil {
		return nil, fmt.Errorf("gravar aparelho: %w", err)
	}
	return device, nil
}
