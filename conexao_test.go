package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/core/coretest"
)

type fakeRouter struct {
	t     *testing.T
	mu    sync.Mutex
	texts []*routerpb.SendText
}

func (r *fakeRouter) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		r.t.Error(err)
	}
	command := &routerpb.Command{}
	if err := protojson.Unmarshal(body, command); err != nil {
		r.t.Errorf("comando %s: %v", body, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if text := command.GetSendText(); text != nil {
		r.texts = append(r.texts, text)
	}
	answer := &routerpb.CommandResult{}
	if person := command.GetGetUserInfo(); person != nil {
		answer.Outcome = &routerpb.CommandResult_GetUserInfo{GetUserInfo: &routerpb.GetUserInfo_Result{
			Sender: &routerpb.Sender{Id: person.GetChat().GetId(), Lid: "190000000000000@lid"},
		}}
	}
	encoded, err := protojson.Marshal(answer)
	if err != nil {
		r.t.Error(err)
	}
	_, _ = w.Write(encoded)
}

func (r *fakeRouter) sent(fragment string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, text := range r.texts {
		if strings.Contains(text.GetText(), fragment) {
			return true
		}
	}
	return false
}

func signedDelivery(t *testing.T, address string, id int, chat, sender types.JID, text string) *http.Request {
	t.Helper()
	message, err := protojson.Marshal(&waE2E.Message{Conversation: proto.String(text)})
	if err != nil {
		t.Fatal(err)
	}
	info := types.MessageInfo{
		MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsGroup: true},
		ID:            fmt.Sprintf("MSG%d", id),
		PushName:      "Dono",
		Timestamp:     time.Now(),
	}
	body, err := json.Marshal(map[string]any{
		"deliveryId": fmt.Sprintf("entrega-%d", id),
		"event":      map[string]any{"message": map[string]any{"text": text}},
		"raw":        map[string]any{"payload": map[string]any{"raw": map[string]any{"info": info, "message": json.RawMessage(message)}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte("assinatura-de-teste"))
	mac.Write(body)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+address+eventsPath, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-signature-sha256", hex.EncodeToString(mac.Sum(nil)))
	return req
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().String()
}

func TestTheBotAnswersThroughTheRouter(t *testing.T) {
	router := &fakeRouter{t: t}
	server := httptest.NewServer(router)
	defer server.Close()
	address := freeAddress(t)
	owner := newPerson("Dono", "5511990000001")
	for name, value := range map[string]string{
		"DATABASE_URL":          coretest.Database(t),
		"BOT_DONO":              owner.jid.User,
		"BOT_NUMERO":            "5511990000000",
		"ZAPORTEIRO_URL":        server.URL,
		"ZAPORTEIRO_CONTA":      "conta",
		"ZAPORTEIRO_TOKEN":      "token-de-teste",
		"ZAPORTEIRO_ASSINATURA": "assinatura-de-teste",
		"ESCUTA_ENDERECO":       address,
	} {
		t.Setenv(name, value)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() { ended <- serve(ctx) }()

	group := types.NewJID("120363000000000001", types.GroupServer)
	says := func(id int, text, answer string) {
		for deadline := time.Now().Add(privateWait); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			resp, err := http.DefaultClient.Do(signedDelivery(t, address, id, group, owner.jid, text))
			if err != nil {
				continue
			}
			if err := resp.Body.Close(); err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("a entrega de %q deu %d", text, resp.StatusCode)
			}
			if router.sent(answer) {
				return
			}
		}
		t.Fatalf("%q não teve resposta com %q", text, answer)
	}
	says(1, "!whitelist", "whitelist")
	says(2, "!comandos", "!comandos")

	stop()
	if err := <-ended; err != nil {
		t.Errorf("desligar deu %v", err)
	}
}

func TestTheRouterNeedsItsWholeConfiguration(t *testing.T) {
	names := []string{"ZAPORTEIRO_CONTA", "ZAPORTEIRO_TOKEN", "ZAPORTEIRO_ASSINATURA"}
	t.Setenv("ZAPORTEIRO_URL", "http://zaporteiro.invalid")
	for _, missing := range names {
		for _, name := range names {
			t.Setenv(name, "x")
		}
		t.Setenv(missing, "")
		if _, err := openConnection(t.Context(), nil); err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("sem %s deu %v", missing, err)
		}
	}
}
