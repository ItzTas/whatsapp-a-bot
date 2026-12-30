package core_test

import (
	"context"
	"errors"
	"testing"

	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"

	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/core"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/core/coretest"
)

func openDevice(t *testing.T, database string, identify core.Identify) (*store.Device, error) {
	t.Helper()
	container, err := sqlstore.New(t.Context(), "pgx", database, waLog.Noop)
	if err != nil {
		t.Fatalf("abrir sessão: %v", err)
	}
	t.Cleanup(func() { _ = container.Close() })
	return core.OfflineDevice(t.Context(), container, identify)
}

func TestOfflineDeviceKeepsTheFirstIdentityAndTheNames(t *testing.T) {
	database := coretest.Database(t)
	jid := types.NewJID("5511990000000", types.DefaultUserServer)
	lid := types.NewJID("190000000000000", types.HiddenUserServer)
	friend := types.NewJID("5511990000002", types.DefaultUserServer)

	created, err := openDevice(t, database, func(context.Context) (types.JID, types.JID, error) { return jid, lid, nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := created.Contacts.PutPushName(t.Context(), friend, "Bia"); err != nil {
		t.Fatal(err)
	}

	reopened, err := openDevice(t, database, func(context.Context) (types.JID, types.JID, error) {
		return types.EmptyJID, types.EmptyJID, errors.New("a conta já é conhecida")
	})
	if err != nil {
		t.Fatal(err)
	}
	if reopened.GetJID() != jid || reopened.GetLID() != lid {
		t.Errorf("aparelho = %s e %s, esperava %s e %s", reopened.GetJID(), reopened.GetLID(), jid, lid)
	}
	contact, err := reopened.Contacts.GetContact(t.Context(), friend)
	if err != nil {
		t.Fatal(err)
	}
	if contact.PushName != "Bia" {
		t.Errorf("nome do contato = %q, esperava Bia", contact.PushName)
	}
}

func TestOfflineDeviceWithoutAnIdentitySavesNothing(t *testing.T) {
	database := coretest.Database(t)
	unreachable := errors.New("fora do ar")
	if _, err := openDevice(t, database, func(context.Context) (types.JID, types.JID, error) {
		return types.EmptyJID, types.EmptyJID, unreachable
	}); !errors.Is(err, unreachable) {
		t.Fatalf("erro = %v, esperava %v", err, unreachable)
	}
	jid := types.NewJID("5511990000000", types.DefaultUserServer)
	device, err := openDevice(t, database, func(context.Context) (types.JID, types.JID, error) { return jid, types.EmptyJID, nil })
	if err != nil {
		t.Fatal(err)
	}
	if device.GetJID() != jid {
		t.Errorf("aparelho = %s, esperava %s", device.GetJID(), jid)
	}
}
