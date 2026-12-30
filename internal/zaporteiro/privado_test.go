package zaporteiro

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/core"
)

func TestAPrivateSessionStartsFromScratchAndEnds(t *testing.T) {
	var calls []string
	wanted := &routerpb.OpenDirectSession{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls = append(calls, req.Method+" "+req.URL.Path)
		if req.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
		}
		if err := protojson.Unmarshal(body, wanted); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"expiresAt": "2027-01-02T03:04:05+00:00"}`))
	}))
	defer server.Close()
	client := New(testConfig(server.URL), newMemoryStore(), waLog.Noop)

	if err := client.OpenPrivate(t.Context(), "jokenpo-1", testGroup, []types.JID{alicePhone, bobPhone}, 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := client.ClosePrivate(t.Context(), "jokenpo-1"); err != nil {
		t.Fatal(err)
	}
	path := "/v1/accounts/conta/direct-sessions/jokenpo-1"
	if want := []string{"DELETE " + path, "PUT " + path, "DELETE " + path}; !slices.Equal(calls, want) {
		t.Errorf("chamadas = %q, esperava %q", calls, want)
	}
	want := &routerpb.OpenDirectSession{GroupId: testGroup.String(), ParticipantIds: []string{alicePhone.String(), bobPhone.String()}, Seconds: 180}
	if !proto.Equal(wanted, want) {
		t.Errorf("pedido = %v, esperava %v", wanted, want)
	}
}

func TestAGroupWithoutPermissionOpensNoPrivateSession(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write(mustJSON(t, &routerpb.CommandError{Code: routerpb.CommandErrorCode_COMMAND_ERROR_CODE_NOT_GRANTED, Message: "sem permissão"}))
	}))
	defer server.Close()
	client := New(testConfig(server.URL), newMemoryStore(), waLog.Noop)
	if err := client.OpenPrivate(t.Context(), "espiao-1", testGroup, []types.JID{alicePhone}, 0); !errors.Is(err, core.ErrNotGranted) {
		t.Errorf("deu %v, esperava %v", err, core.ErrNotGranted)
	}
}
