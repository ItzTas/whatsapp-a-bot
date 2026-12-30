package zaporteiro

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

func userAnswer(lid string) *routerpb.CommandResult {
	return &routerpb.CommandResult{Outcome: &routerpb.CommandResult_GetUserInfo{GetUserInfo: &routerpb.GetUserInfo_Result{
		Sender: &routerpb.Sender{Id: alicePhone.String(), Lid: lid}, Status: "ocupada",
	}}}
}

func TestTheStatusOfEachPersonIsRead(t *testing.T) {
	router, client := newRouter(t)
	router.answers["get_user_info"] = userAnswer(aliceLID.String())
	people, err := client.GetUserInfo(t.Context(), []types.JID{aliceLID, bobPhone})
	if err != nil {
		t.Fatal(err)
	}
	for _, person := range []types.JID{aliceLID, bobPhone} {
		if status := people[person].Status; status != "ocupada" {
			t.Errorf("recado de %s = %q", person, status)
		}
	}
	if len(router.calls) != 2 {
		t.Errorf("saíram %d pedidos, esperava 2", len(router.calls))
	}
}

func TestAProfilePicture(t *testing.T) {
	router, client := newRouter(t)
	router.answers["get_avatar"] = &routerpb.CommandResult{Outcome: &routerpb.CommandResult_GetAvatar{GetAvatar: &routerpb.GetAvatar_Result{Url: "https://foto.invalid/a.jpg"}}}
	picture, err := client.GetProfilePictureInfo(t.Context(), alicePhone, nil)
	if err != nil || picture.URL != "https://foto.invalid/a.jpg" {
		t.Errorf("foto = %+v, %v", picture, err)
	}

	for code, notSet := range map[routerpb.CommandErrorCode]bool{
		routerpb.CommandErrorCode_COMMAND_ERROR_CODE_PROVIDER_REFUSED: true,
		routerpb.CommandErrorCode_COMMAND_ERROR_CODE_PROVIDER_ERROR:   false,
	} {
		router.refusal, router.status = &routerpb.CommandError{Code: code, Message: "o motivo"}, http.StatusBadGateway
		if _, err := client.GetProfilePictureInfo(t.Context(), alicePhone, nil); err == nil || errors.Is(err, whatsmeow.ErrProfilePictureNotSet) != notSet {
			t.Errorf("%s deu %v", code, err)
		}
	}
}

type transport func(req *http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestTheIdentityOfTheAccountIsAskedUntilItIsKnown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		router := &fakeRouter{t: t}
		attempts := 0
		client := New(testConfig("http://zaporteiro.invalid"), newMemoryStore(), waLog.Noop)
		client.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
			attempts++
			if attempts == 1 {
				return nil, errors.New("fora do ar")
			}
			lid := map[bool]string{true: aliceLID.String()}[attempts == 3]
			router.answers = map[string]proto.Message{"get_user_info": userAnswer(lid)}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			return recorder.Result(), nil
		})
		jid, lid, err := client.Identity(t.Context())
		if err != nil || jid != alicePhone || lid != aliceLID || attempts != 3 {
			t.Errorf("identidade = %s, %s, %v em %d tentativas", jid, lid, err, attempts)
		}

		client.http.Transport = transport(func(*http.Request) (*http.Response, error) { return nil, errors.New("fora do ar") })
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		if _, _, err := client.Identity(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("sem resposta deu %v", err)
		}
	})
}

func TestTheConnectionFollowsTheAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := New(testConfig(""), newMemoryStore(), waLog.Noop)
		if !client.IsLoggedIn() || !client.WaitForConnection(time.Second) {
			t.Error("sem nenhum aviso, a conta conta como conectada")
		}
		client.SetConnected(false)
		if client.IsLoggedIn() || client.WaitForConnection(time.Second) {
			t.Error("a conta caiu e continua como conectada")
		}
		time.AfterFunc(time.Second, func() { client.SetConnected(true) })
		if !client.WaitForConnection(time.Minute) || !client.IsLoggedIn() {
			t.Error("a conta voltou e continua como caída")
		}
	})
}
