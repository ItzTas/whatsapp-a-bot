package zaporteiro

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const testSecret = "segredo-de-teste"

var (
	testGroup  = types.NewJID("120363000000000000", types.GroupServer)
	aliceLID   = types.NewJID("100000000000000", types.HiddenUserServer)
	alicePhone = types.NewJID("5500000000000", types.DefaultUserServer)
	bobPhone   = types.NewJID("5500000000001", types.DefaultUserServer)
)

type memoryStore struct {
	store.ContactStore
	store.LIDStore
	mu    sync.Mutex
	names map[types.JID]string
	pairs map[types.JID]types.JID
}

func newMemoryStore() *memoryStore {
	return &memoryStore{names: map[types.JID]string{}, pairs: map[types.JID]types.JID{}}
}

func (s *memoryStore) PutPushName(_ context.Context, user types.JID, name string) (bool, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.names[user]
	s.names[user] = name
	return previous != name, previous, nil
}

func (s *memoryStore) PutLIDMapping(_ context.Context, lid, phone types.JID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pairs[lid] = phone
	return nil
}

func (s *memoryStore) GetPNForLID(_ context.Context, lid types.JID) (types.JID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pairs[lid], nil
}

func (s *memoryStore) PutManyLIDMappings(ctx context.Context, pairs []store.LIDMapping) error {
	for _, pair := range pairs {
		if pair.LID.IsEmpty() || pair.PN.IsEmpty() {
			continue
		}
		if err := s.PutLIDMapping(ctx, pair.LID, pair.PN); err != nil {
			return err
		}
	}
	return nil
}

func (s *memoryStore) client() *whatsmeow.Client {
	return whatsmeow.NewClient(&store.Device{Contacts: s, LIDs: s}, waLog.Noop)
}

type inbox struct {
	mu          sync.Mutex
	messages    []*events.Message
	changes     []*events.GroupInfo
	connections []bool
}

func (i *inbox) handlers() Handlers {
	return Handlers{
		Message: func(evt *events.Message) {
			i.mu.Lock()
			defer i.mu.Unlock()
			i.messages = append(i.messages, evt)
		},
		GroupInfo: func(evt *events.GroupInfo) {
			i.mu.Lock()
			defer i.mu.Unlock()
			i.changes = append(i.changes, evt)
		},
		Connection: func(connected bool) {
			i.mu.Lock()
			defer i.mu.Unlock()
			i.connections = append(i.connections, connected)
		},
	}
}

func aliceInfo(id string) types.MessageInfo {
	return types.MessageInfo{
		MessageSource: types.MessageSource{Chat: testGroup, Sender: types.NewADJID(aliceLID.User, types.LIDDomain, 3), SenderAlt: alicePhone, IsGroup: true},
		ID:            id,
		PushName:      "Alice",
		Timestamp:     time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC),
	}
}

func mustJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	encoded, err := json.Marshal(value)
	if message, ok := value.(proto.Message); ok {
		encoded, err = protojson.Marshal(message)
	}
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func deliveryBody(t *testing.T, id string, event *routerpb.Event, payload map[string]any) []byte {
	t.Helper()
	return mustJSON(t, map[string]any{
		"deliveryId": id,
		"accountId":  "conta",
		"provider":   "gowa",
		"event":      mustJSON(t, event),
		"raw":        map[string]any{"event": "message", "device_id": "conta", "payload": payload},
	})
}

func messageBody(t *testing.T, id string, info types.MessageInfo, content *waE2E.Message, event *routerpb.Event) []byte {
	t.Helper()
	return deliveryBody(t, id, event, map[string]any{
		"id":  info.ID,
		"raw": map[string]any{"info": info, "message": mustJSON(t, content)},
	})
}

func post(receiver *Receiver, body []byte, secret string) int {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	req := httptest.NewRequest(http.MethodPost, "/eventos", strings.NewReader(string(body)))
	req.Header.Set("x-signature-sha256", hex.EncodeToString(mac.Sum(nil)))
	recorder := httptest.NewRecorder()
	receiver.ServeHTTP(recorder, req)
	return recorder.Code
}

func receiveOne(t *testing.T, content *waE2E.Message, event *routerpb.Event) *events.Message {
	t.Helper()
	d, err := decodeDelivery(messageBody(t, "entrega", aliceInfo("MSG"), content, event))
	if err != nil {
		t.Fatal(err)
	}
	return d.message
}

func textEvent() *routerpb.Event {
	return &routerpb.Event{Kind: &routerpb.Event_Message{Message: &routerpb.Message{}}}
}

func TestASignedMessageReachesTheBotWithItsSender(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var received inbox
		known := newMemoryStore()
		receiver := NewReceiver(testSecret, known.client(), received.handlers())
		body := messageBody(t, "e1", aliceInfo("MSG1"), &waE2E.Message{Conversation: proto.String("oi")}, textEvent())

		if code := post(receiver, body, "outro-segredo"); code != http.StatusUnauthorized {
			t.Errorf("assinatura errada respondeu %d", code)
		}
		if code := post(receiver, body, testSecret); code != http.StatusOK {
			t.Errorf("entrega certa respondeu %d", code)
		}
		synctest.Wait()

		if len(received.messages) != 1 {
			t.Fatalf("chegaram %d mensagens, esperava 1", len(received.messages))
		}
		evt := received.messages[0]
		if evt.Message.GetConversation() != "oi" || evt.IsEdit {
			t.Errorf("mensagem = %v, edição = %v", evt.Message, evt.IsEdit)
		}
		if want := aliceInfo("MSG1"); evt.Info.Sender != want.Sender || evt.Info.SenderAlt != want.SenderAlt || evt.Info.Chat != want.Chat || !evt.Info.Timestamp.Equal(want.Timestamp) {
			t.Errorf("info = %+v, esperava %+v", evt.Info, want)
		}
		if known.names[aliceLID] != "Alice" || known.names[alicePhone] != "Alice" {
			t.Errorf("nomes = %v", known.names)
		}
		if known.pairs[aliceLID] != alicePhone {
			t.Errorf("pares = %v", known.pairs)
		}
	})
}

func TestRepeatsAreIgnoredForTenMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var received inbox
		receiver := NewReceiver(testSecret, newMemoryStore().client(), received.handlers())
		first := messageBody(t, "e1", aliceInfo("MSG1"), &waE2E.Message{Conversation: proto.String("oi")}, textEvent())
		sameMessage := messageBody(t, "e2", aliceInfo("MSG1"), &waE2E.Message{Conversation: proto.String("oi")}, textEvent())
		other := messageBody(t, "e3", aliceInfo("MSG2"), &waE2E.Message{Conversation: proto.String("tchau")}, textEvent())

		for _, body := range [][]byte{first, first, sameMessage, other} {
			if code := post(receiver, body, testSecret); code != http.StatusOK {
				t.Errorf("respondeu %d", code)
			}
			synctest.Wait()
		}
		ids := make([]string, len(received.messages))
		for i, evt := range received.messages {
			ids[i] = evt.Info.ID
		}
		if !slices.Equal(ids, []string{"MSG1", "MSG2"}) {
			t.Fatalf("chegaram %v", ids)
		}

		time.Sleep(repeatWindow + time.Second)
		post(receiver, first, testSecret)
		synctest.Wait()
		if len(received.messages) != 3 {
			t.Errorf("depois da janela chegaram %d mensagens, esperava 3", len(received.messages))
		}
	})
}

func TestTheAccountAndGroupEventsReachTheBot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var received inbox
		receiver := NewReceiver(testSecret, newMemoryStore().client(), received.handlers())
		account := func(kind routerpb.AccountEventKind) *routerpb.Event {
			return &routerpb.Event{Kind: &routerpb.Event_AccountEvent{AccountEvent: &routerpb.AccountEvent{Kind: kind}}}
		}
		change := &routerpb.Event{
			Chat: &routerpb.Chat{Id: testGroup.String()},
			Kind: &routerpb.Event_GroupChange{GroupChange: &routerpb.GroupChange{Added: []string{alicePhone.String()}, Removed: []string{bobPhone.String()}}},
		}
		for id, event := range map[string]*routerpb.Event{
			"mudança": change,
			"outro":   {Kind: &routerpb.Event_Other{Other: &routerpb.Other{Type: "call.offer"}}},
		} {
			if code := post(receiver, deliveryBody(t, id, event, nil), testSecret); code != http.StatusOK {
				t.Errorf("%s respondeu %d", id, code)
			}
		}
		for _, kind := range []routerpb.AccountEventKind{
			routerpb.AccountEventKind_ACCOUNT_EVENT_KIND_CONNECTED,
			routerpb.AccountEventKind_ACCOUNT_EVENT_KIND_HISTORY_SYNC,
			routerpb.AccountEventKind_ACCOUNT_EVENT_KIND_DISCONNECTED,
			routerpb.AccountEventKind_ACCOUNT_EVENT_KIND_CONNECTED,
			routerpb.AccountEventKind_ACCOUNT_EVENT_KIND_LOGGED_OUT,
		} {
			post(receiver, deliveryBody(t, kind.String()+time.Now().String(), account(kind), nil), testSecret)
			synctest.Wait()
			time.Sleep(time.Second)
		}

		if !slices.Equal(received.connections, []bool{true, false, true, false}) {
			t.Errorf("conexões = %v", received.connections)
		}
		post(receiver, messageBody(t, "mensagem", aliceInfo("MSG"), &waE2E.Message{Conversation: proto.String("oi")}, textEvent()), testSecret)
		synctest.Wait()
		if !slices.Equal(received.connections, []bool{true, false, true, false, true}) {
			t.Errorf("depois de uma mensagem, conexões = %v", received.connections)
		}
		if len(received.changes) != 1 {
			t.Fatalf("chegaram %d mudanças de grupo, esperava 1", len(received.changes))
		}
		got := received.changes[0]
		if got.JID != testGroup || !slices.Equal(got.Join, []types.JID{alicePhone}) || !slices.Equal(got.Leave, []types.JID{bobPhone}) {
			t.Errorf("mudança = %+v", got)
		}
		if len(received.messages) != 1 {
			t.Errorf("chegaram %d mensagens, esperava 1", len(received.messages))
		}
	})
}

type errorRecorder struct {
	waLog.Logger
	errors []string
}

func (r *errorRecorder) Errorf(msg string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(msg, args...))
}

func TestAMessageWithoutTheRawEventSaysHowToFixTheFormat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var received inbox
		log := &errorRecorder{Logger: waLog.Noop}
		client := newMemoryStore().client()
		client.Log = log
		post(NewReceiver(testSecret, client, received.handlers()), deliveryBody(t, "e1", textEvent(), nil), testSecret)
		synctest.Wait()
		if len(received.messages) != 0 || len(log.errors) != 1 || !strings.Contains(log.errors[0], "Canonical and raw GOWA events") {
			t.Errorf("chegaram %d mensagens, log = %v", len(received.messages), log.errors)
		}
	})
}

func TestABrokenBodyIsRefused(t *testing.T) {
	receiver := NewReceiver(testSecret, newMemoryStore().client(), Handlers{})
	for _, body := range []string{"", "{", `{"event": 3}`, `{"raw": {"payload": {"raw": {"info": {"Chat": 5}}}}}`} {
		if code := post(receiver, []byte(body), testSecret); code != http.StatusBadRequest {
			t.Errorf("%q respondeu %d", body, code)
		}
	}
}

func TestAnEditIsMarked(t *testing.T) {
	edit := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Key:           &waCommon.MessageKey{ID: proto.String("ANTIGA")},
		Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		EditedMessage: &waE2E.Message{Conversation: proto.String("novo")},
	}}
	evt := receiveOne(t, edit, &routerpb.Event{Kind: &routerpb.Event_MessageEdit{MessageEdit: &routerpb.MessageEdit{TargetMessageId: "ANTIGA", Text: "novo"}}})
	if !evt.IsEdit || !proto.Equal(evt.Message, edit) {
		t.Errorf("edição = %v, mensagem = %v", evt.IsEdit, evt.Message)
	}
}

func TestAPollVoteComesOpened(t *testing.T) {
	yes := sha256.Sum256([]byte("Sim"))
	sealed := func() *waE2E.Message {
		return &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{
			PollCreationMessageKey: &waCommon.MessageKey{ID: proto.String("ENQUETE")},
			Vote:                   &waE2E.PollEncValue{EncPayload: []byte("cifrado"), EncIV: []byte("iv")},
		}}
	}
	voted := func(hashes ...string) *routerpb.Event {
		return &routerpb.Event{Kind: &routerpb.Event_PollVote{PollVote: &routerpb.PollVote{PollMessageId: "ENQUETE", OptionHashes: hashes}}}
	}

	for name, c := range map[string]struct {
		event *routerpb.Event
		want  [][]byte
		err   error
	}{
		"uma opção":         {event: voted(base64.StdEncoding.EncodeToString(yes[:])), want: [][]byte{yes[:]}},
		"voto retirado":     {event: voted()},
		"voto que não abre": {event: &routerpb.Event{Kind: &routerpb.Event_Other{Other: &routerpb.Other{Type: "message"}}}, err: errClosedVote},
	} {
		t.Run(name, func(t *testing.T) {
			evt := receiveOne(t, sealed(), c.event)
			if id := evt.Message.GetPollUpdateMessage().GetPollCreationMessageKey().GetID(); id != "ENQUETE" {
				t.Errorf("enquete = %q", id)
			}
			vote, err := (&Client{}).DecryptPollVote(t.Context(), evt)
			if !errors.Is(err, c.err) {
				t.Fatalf("erro = %v, esperava %v", err, c.err)
			}
			if !slices.EqualFunc(vote.GetSelectedOptions(), c.want, slices.Equal) {
				t.Errorf("voto = %x, esperava %x", vote.GetSelectedOptions(), c.want)
			}
		})
	}
}

func TestMediaCarriesTheReferenceToDownloadIt(t *testing.T) {
	reference := func(ref string) *routerpb.Media { return &routerpb.Media{MediaRef: ref} }
	event := &routerpb.Event{Kind: &routerpb.Event_Message{Message: &routerpb.Message{Media: reference("própria"), QuotedMedia: reference("citada")}}}
	path := proto.String("/caminho/do/whatsapp")

	for name, content := range map[string]*waE2E.Message{
		"imagem":    {ImageMessage: &waE2E.ImageMessage{DirectPath: path}},
		"vídeo":     {VideoMessage: &waE2E.VideoMessage{DirectPath: path}},
		"áudio":     {AudioMessage: &waE2E.AudioMessage{DirectPath: path}},
		"documento": {DocumentMessage: &waE2E.DocumentMessage{DirectPath: path}},
		"figurinha": {StickerMessage: &waE2E.StickerMessage{DirectPath: path}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := directPath(receiveOne(t, content, event).Message); got != "própria" {
				t.Errorf("mídia aponta pra %q", got)
			}
			reply := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text:        proto.String("!figurinha"),
				ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("FOTO"), QuotedMessage: content},
			}}
			quoted := receiveOne(t, reply, event).Message.GetExtendedTextMessage().GetContextInfo().GetQuotedMessage()
			if got := directPath(quoted); got != "citada" {
				t.Errorf("mídia citada aponta pra %q", got)
			}
		})
	}
}

func directPath(msg *waE2E.Message) string {
	for _, media := range []whatsmeow.DownloadableMessage{msg.GetImageMessage(), msg.GetVideoMessage(), msg.GetAudioMessage(), msg.GetDocumentMessage(), msg.GetStickerMessage()} {
		if path := media.GetDirectPath(); path != "" {
			return path
		}
	}
	return ""
}
