package zaporteiro

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const (
	deliveryMaxBytes = 64 << 20
	repeatWindow     = 10 * time.Minute
)

type Handlers struct {
	Message    func(evt *events.Message)
	GroupInfo  func(evt *events.GroupInfo)
	Connection func(connected bool)
}

type Receiver struct {
	secret     []byte
	client     *whatsmeow.Client
	handlers   Handlers
	deliveries recent[struct{}]
	messages   recent[struct{}]
}

func NewReceiver(secret string, client *whatsmeow.Client, handlers Handlers) *Receiver {
	return &Receiver{
		secret:     []byte(secret),
		client:     client,
		handlers:   handlers,
		deliveries: recent[struct{}]{lifetime: repeatWindow},
		messages:   recent[struct{}]{lifetime: repeatWindow},
	}
}

func (r *Receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, deliveryMaxBytes))
	if err != nil {
		r.client.Log.Errorf("ler entrega do zaporteiro: %v", err)
		http.Error(w, "não deu pra ler o corpo", http.StatusBadRequest)
		return
	}
	if !r.signed(body, req.Header.Get("x-signature-sha256")) {
		http.Error(w, "assinatura errada", http.StatusUnauthorized)
		return
	}
	d, err := decodeDelivery(body)
	if err != nil {
		r.client.Log.Errorf("entender entrega do zaporteiro: %v", err)
		http.Error(w, "entrega inválida", http.StatusBadRequest)
		return
	}
	if !r.deliveries.add(d.GetDeliveryId(), struct{}{}) {
		return
	}
	go r.handle(context.WithoutCancel(req.Context()), d)
}

func (r *Receiver) signed(body []byte, signature string) bool {
	received, err := hex.DecodeString(signature)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, r.secret)
	mac.Write(body)
	return hmac.Equal(received, mac.Sum(nil))
}

func (r *Receiver) handle(ctx context.Context, d *delivery) {
	switch {
	case d.message != nil:
		r.handleMessage(ctx, d.message)
	case d.GetEvent().GetGroupChange() != nil:
		r.handlers.GroupInfo(groupInfo(d.GetEvent()))
	case d.GetEvent().GetAccountEvent() != nil:
		r.handleAccount(d.GetEvent().GetAccountEvent().GetKind())
	case d.GetEvent().GetMessage() != nil:
		r.client.Log.Errorf("a mensagem chegou sem o evento do GOWA, então foi ignorada: no painel do zaporteiro, muda o formato do bot pra Canonical and raw GOWA events")
	}
}

func (r *Receiver) handleMessage(ctx context.Context, evt *events.Message) {
	info := evt.Info
	key := fmt.Sprintf("%s|%s|%s|%d", info.Chat, info.Sender, info.ID, info.Timestamp.UnixNano())
	if !r.messages.add(key, struct{}{}) {
		return
	}
	r.handlers.Connection(true)
	r.remember(ctx, info)
	r.handlers.Message(evt)
}

func (r *Receiver) remember(ctx context.Context, info types.MessageInfo) {
	r.client.StoreLIDPNMapping(ctx, info.SenderAlt.ToNonAD(), info.Sender.ToNonAD())
	r.client.StoreLIDPNMapping(ctx, info.RecipientAlt.ToNonAD(), info.Chat)
	if info.PushName == "" {
		return
	}
	for _, person := range []types.JID{info.Sender.ToNonAD(), info.SenderAlt.ToNonAD()} {
		if person.IsEmpty() {
			continue
		}
		if _, _, err := r.client.Store.Contacts.PutPushName(ctx, person, info.PushName); err != nil {
			r.client.Log.Errorf("gravar o nome de %s: %v", person, err)
		}
	}
}

func (r *Receiver) handleAccount(kind routerpb.AccountEventKind) {
	switch kind {
	case routerpb.AccountEventKind_ACCOUNT_EVENT_KIND_CONNECTED:
		r.handlers.Connection(true)
	case routerpb.AccountEventKind_ACCOUNT_EVENT_KIND_DISCONNECTED:
		r.handlers.Connection(false)
	case routerpb.AccountEventKind_ACCOUNT_EVENT_KIND_LOGGED_OUT, routerpb.AccountEventKind_ACCOUNT_EVENT_KIND_PAIRING_REQUIRED:
		r.client.Log.Errorf("a conta saiu do WhatsApp, pareia de novo no gateway")
		r.handlers.Connection(false)
	}
}
