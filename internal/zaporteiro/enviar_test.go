package zaporteiro

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/core"
)

type fakeRouter struct {
	t       *testing.T
	mu      sync.Mutex
	calls   []*routerpb.Command
	answers map[string]proto.Message
	refusal *routerpb.CommandError
	status  int
	store   *memoryStore
}

func testConfig(url string) Config {
	return Config{URL: url, Account: "conta", Token: "token-de-teste", Number: alicePhone.User}
}

func newRouter(t *testing.T) (*fakeRouter, *Client) {
	t.Helper()
	router := &fakeRouter{t: t, answers: map[string]proto.Message{}, store: newMemoryStore()}
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return router, New(testConfig(server.URL), router.store, waLog.Noop)
}

func (r *fakeRouter) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if got := req.Header.Get("Authorization"); got != "Bearer token-de-teste" {
		r.t.Errorf("autorização = %q", got)
	}
	if req.Method != http.MethodPost || req.URL.Path != "/v1/accounts/conta/commands" {
		r.t.Errorf("chamada = %s %s", req.Method, req.URL.Path)
	}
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
	r.calls = append(r.calls, command)
	if r.refusal != nil {
		w.WriteHeader(r.status)
		_, _ = w.Write(mustJSON(r.t, r.refusal))
		return
	}
	name := command.ProtoReflect().WhichOneof(command.ProtoReflect().Descriptor().Oneofs().ByName("kind")).TextName()
	answer, found := r.answers[name]
	if !found {
		answer = &routerpb.CommandResult{}
	}
	_, _ = w.Write(mustJSON(r.t, answer))
}

func (r *fakeRouter) only() *routerpb.Command {
	r.t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) != 1 {
		r.t.Fatalf("o zaporteiro recebeu %d chamadas, esperava 1", len(r.calls))
	}
	return r.calls[0]
}

func replyInfo() *waE2E.ContextInfo {
	return &waE2E.ContextInfo{
		StanzaID:     proto.String("CITADA"),
		Participant:  proto.String("100000000000000:3@lid"),
		MentionedJID: []string{alicePhone.String()},
	}
}

func TestEachContentBecomesItsCommand(t *testing.T) {
	builder := whatsmeow.NewClient(newMemoryStore().client().Store, nil)
	chat := &routerpb.Chat{Id: testGroup.String()}
	mentioned := []string{alicePhone.String()}
	pin := func(kind waE2E.PinInChatMessage_Type, seconds uint32) *waE2E.Message {
		return &waE2E.Message{
			PinInChatMessage:   &waE2E.PinInChatMessage{Key: builder.BuildMessageKey(testGroup, aliceLID, "ALVO"), Type: kind.Enum()},
			MessageContextInfo: &waE2E.MessageContextInfo{MessageAddOnDurationInSecs: proto.Uint32(seconds)},
		}
	}

	for name, c := range map[string]struct {
		content *waE2E.Message
		want    *routerpb.Command
	}{
		"texto": {
			content: &waE2E.Message{Conversation: proto.String("oi")},
			want:    &routerpb.Command{Kind: &routerpb.Command_SendText{SendText: &routerpb.SendText{Chat: chat, Text: "oi"}}},
		},
		"resposta com menção": {
			content: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("oi"), ContextInfo: replyInfo()}},
			want: &routerpb.Command{Kind: &routerpb.Command_SendText{SendText: &routerpb.SendText{
				Chat: chat, Text: "oi", QuotedMessageId: "CITADA", QuotedSenderId: aliceLID.String(), Mentions: mentioned,
			}}},
		},
		"enquete": {
			content: builder.BuildPollCreation("Quem?", []string{"Eu", "Você"}, 1),
			want: &routerpb.Command{Kind: &routerpb.Command_SendPoll{SendPoll: &routerpb.SendPoll{
				Chat: chat, Question: "Quem?", Options: []string{"Eu", "Você"}, MaxAnswers: 1,
			}}},
		},
		"reação": {
			content: builder.BuildReaction(testGroup, aliceLID, "ALVO", "🔥"),
			want: &routerpb.Command{Kind: &routerpb.Command_SendReaction{SendReaction: &routerpb.SendReaction{
				Chat: chat, TargetMessageId: "ALVO", TargetSenderId: aliceLID.String(), Emoji: "🔥",
			}}},
		},
		"apagar a própria": {
			content: builder.BuildRevoke(testGroup, types.EmptyJID, "ALVO"),
			want: &routerpb.Command{Kind: &routerpb.Command_DeleteMessage{DeleteMessage: &routerpb.DeleteMessage{
				Chat: chat, TargetMessageId: "ALVO", TargetFromMe: true,
			}}},
		},
		"apagar a de outra pessoa": {
			content: builder.BuildRevoke(testGroup, aliceLID, "ALVO"),
			want: &routerpb.Command{Kind: &routerpb.Command_DeleteMessage{DeleteMessage: &routerpb.DeleteMessage{
				Chat: chat, TargetMessageId: "ALVO", TargetSenderId: aliceLID.String(),
			}}},
		},
		"editar": {
			content: builder.BuildEdit(testGroup, "ALVO", core.MentionMessage("novo", []types.JID{alicePhone})),
			want: &routerpb.Command{Kind: &routerpb.Command_EditMessage{EditMessage: &routerpb.EditMessage{
				Chat: chat, TargetMessageId: "ALVO", Text: "novo", Mentions: mentioned,
			}}},
		},
		"fixar": {
			content: pin(waE2E.PinInChatMessage_PIN_FOR_ALL, 86400),
			want: &routerpb.Command{Kind: &routerpb.Command_PinMessage{PinMessage: &routerpb.PinMessage{
				Chat: chat, TargetMessageId: "ALVO", TargetSenderId: aliceLID.String(), Seconds: 86400,
			}}},
		},
		"desfixar": {
			content: pin(waE2E.PinInChatMessage_UNPIN_FOR_ALL, 0),
			want: &routerpb.Command{Kind: &routerpb.Command_PinMessage{PinMessage: &routerpb.PinMessage{
				Chat: chat, TargetMessageId: "ALVO", TargetSenderId: aliceLID.String(),
			}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			router, client := newRouter(t)
			if _, err := client.SendMessage(t.Context(), testGroup, c.content); err != nil {
				t.Fatal(err)
			}
			if got := router.only(); !proto.Equal(got, c.want) {
				t.Errorf("comando = %v\nesperava = %v", got, c.want)
			}
		})
	}
}

func TestMediaGoesWithItsBytes(t *testing.T) {
	data := []byte("bytes da mídia")
	base := func(kind routerpb.MediaKind, mime string) *routerpb.SendMedia {
		return &routerpb.SendMedia{Chat: &routerpb.Chat{Id: testGroup.String()}, Kind: kind, MimeType: mime, Data: data}
	}
	captioned := base(routerpb.MediaKind_MEDIA_KIND_VIDEO, "video/mp4")
	captioned.Gif, captioned.Caption = true, "olha"
	captioned.QuotedMessageId, captioned.QuotedSenderId, captioned.Mentions = "CITADA", aliceLID.String(), []string{alicePhone.String()}
	document := base(routerpb.MediaKind_MEDIA_KIND_DOCUMENT, "audio/mpeg")
	document.FileName = "música.mp3"

	for name, c := range map[string]struct {
		content func(path *string) *waE2E.Message
		want    *routerpb.SendMedia
	}{
		"imagem": {
			content: func(path *string) *waE2E.Message {
				return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{DirectPath: path, Mimetype: proto.String("image/png")}}
			},
			want: base(routerpb.MediaKind_MEDIA_KIND_IMAGE, "image/png"),
		},
		"gif com legenda, menção e resposta": {
			content: func(path *string) *waE2E.Message {
				return &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
					DirectPath: path, Mimetype: proto.String("video/mp4"), GifPlayback: proto.Bool(true), Caption: proto.String("olha"), ContextInfo: replyInfo(),
				}}
			},
			want: captioned,
		},
		"documento": {
			content: func(path *string) *waE2E.Message {
				return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{DirectPath: path, Mimetype: proto.String("audio/mpeg"), FileName: proto.String("música.mp3")}}
			},
			want: document,
		},
		"figurinha": {
			content: func(path *string) *waE2E.Message {
				return &waE2E.Message{StickerMessage: &waE2E.StickerMessage{DirectPath: path, Mimetype: proto.String("image/webp")}}
			},
			want: base(routerpb.MediaKind_MEDIA_KIND_STICKER, "image/webp"),
		},
		"áudio": {
			content: func(path *string) *waE2E.Message {
				return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{DirectPath: path, Mimetype: proto.String("audio/mpeg")}}
			},
			want: base(routerpb.MediaKind_MEDIA_KIND_AUDIO, "audio/mpeg"),
		},
		"mensagem de voz": {
			content: func(path *string) *waE2E.Message {
				return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{DirectPath: path, Mimetype: proto.String("audio/ogg"), PTT: proto.Bool(true)}}
			},
			want: base(routerpb.MediaKind_MEDIA_KIND_VOICE_NOTE, "audio/ogg"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			router, client := newRouter(t)
			up, err := client.UploadReader(t.Context(), bytes.NewReader(data), nil, whatsmeow.MediaDocument)
			if err != nil {
				t.Fatal(err)
			}
			if up.FileLength != uint64(len(data)) {
				t.Errorf("tamanho = %d", up.FileLength)
			}
			content := c.content(proto.String(up.DirectPath))
			if _, err := client.SendMessage(t.Context(), testGroup, content); err != nil {
				t.Fatal(err)
			}
			if got := router.only().GetSendMedia(); !proto.Equal(got, c.want) {
				t.Errorf("mídia = %v\nesperava = %v", got, c.want)
			}
		})
	}
}

func TestTheSameBytesCanBeSentTwiceAtOnce(t *testing.T) {
	router, client := newRouter(t)
	image := func() *waE2E.Message {
		up, err := client.Upload(t.Context(), []byte("igual"), whatsmeow.MediaImage)
		if err != nil {
			t.Fatal(err)
		}
		return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{DirectPath: proto.String(up.DirectPath), Mimetype: proto.String("image/png")}}
	}
	for _, content := range []*waE2E.Message{image(), image()} {
		if _, err := client.SendMessage(t.Context(), testGroup, content); err != nil {
			t.Error(err)
		}
	}
	if len(router.calls) != 2 {
		t.Errorf("saíram %d mídias, esperava 2", len(router.calls))
	}
}

func TestWhatCannotBeSentNeverReachesTheRouter(t *testing.T) {
	router, client := newRouter(t)
	tooBig := io.LimitReader(zeros{}, maxSendBytes+1)
	if _, err := client.UploadReader(t.Context(), tooBig, nil, whatsmeow.MediaDocument); !errors.Is(err, errMediaTooBig) {
		t.Errorf("mídia grande demais deu %v", err)
	}
	for name, c := range map[string]struct {
		content *waE2E.Message
		want    error
	}{
		"conteúdo desconhecido": {&waE2E.Message{LocationMessage: &waE2E.LocationMessage{}}, errUnknownContent},
		"mídia sem bytes":       {&waE2E.Message{ImageMessage: &waE2E.ImageMessage{DirectPath: proto.String("sumiu")}}, errMediaGone},
	} {
		if _, err := client.SendMessage(t.Context(), testGroup, c.content); !errors.Is(err, c.want) {
			t.Errorf("%s deu %v, esperava %v", name, err, c.want)
		}
	}
	if len(router.calls) != 0 {
		t.Errorf("o zaporteiro recebeu %v", router.calls)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestUploadedBytesLeaveTheMemory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		uploads := recent[[]byte]{lifetime: uploadLifetime}
		uploads.add("foto", []byte("bytes"))
		time.Sleep(uploadLifetime - time.Second)
		if data, found := uploads.take("foto"); !found || string(data) != "bytes" {
			t.Errorf("antes do prazo veio %q, %v", data, found)
		}
		uploads.add("outra", []byte("bytes"))
		time.Sleep(uploadLifetime + time.Second)
		if _, found := uploads.take("outra"); found {
			t.Error("os bytes continuam na memória depois do prazo")
		}
	})
}

func TestTheAnswerCarriesTheIDAndTheTime(t *testing.T) {
	at := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	router, client := newRouter(t)
	router.answers["send_text"] = &routerpb.CommandResult{Outcome: &routerpb.CommandResult_SendText{SendText: &routerpb.SendText_Result{MessageId: "TEXTO", Timestamp: timestamppb.New(at)}}}
	router.answers["send_poll"] = &routerpb.CommandResult{Outcome: &routerpb.CommandResult_SendPoll{SendPoll: &routerpb.SendPoll_Result{MessageId: "ENQUETE"}}}

	text, err := client.SendMessage(t.Context(), testGroup, &waE2E.Message{Conversation: proto.String("oi")})
	if err != nil {
		t.Fatal(err)
	}
	if text.ID != "TEXTO" || !text.Timestamp.Equal(at) {
		t.Errorf("resposta do texto = %+v", text)
	}
	before := time.Now()
	poll, err := client.SendMessage(t.Context(), testGroup, &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("?")}})
	if err != nil {
		t.Fatal(err)
	}
	if poll.ID != "ENQUETE" || poll.Timestamp.Before(before) {
		t.Errorf("resposta da enquete = %+v", poll)
	}
}

func TestDownloadAsksForTheReference(t *testing.T) {
	router, client := newRouter(t)
	router.answers["download_media"] = &routerpb.CommandResult{Outcome: &routerpb.CommandResult_DownloadMedia{DownloadMedia: &routerpb.DownloadMedia_Result{Data: []byte("foto")}}}
	data, err := client.Download(t.Context(), &waE2E.ImageMessage{DirectPath: proto.String("referência")})
	if err != nil || string(data) != "foto" {
		t.Errorf("veio %q, %v", data, err)
	}
	if ref := router.only().GetDownloadMedia().GetMediaRef(); ref != "referência" {
		t.Errorf("pediu %q", ref)
	}
}

func TestTypingNotices(t *testing.T) {
	for state, want := range map[types.ChatPresence]routerpb.PresenceState{
		types.ChatPresenceComposing: routerpb.PresenceState_PRESENCE_STATE_COMPOSING,
		types.ChatPresencePaused:    routerpb.PresenceState_PRESENCE_STATE_PAUSED,
	} {
		router, client := newRouter(t)
		if err := client.SendChatPresence(t.Context(), testGroup, state, types.ChatPresenceMediaText); err != nil {
			t.Fatal(err)
		}
		if got := router.only().GetSetPresence(); got.GetState() != want || got.GetChat().GetId() != testGroup.String() {
			t.Errorf("%s virou %v", state, got)
		}
	}
}

func TestARefusalSaysWhyAndIsNotRepeated(t *testing.T) {
	for code, c := range map[routerpb.CommandErrorCode]struct {
		status int
		is     error
	}{
		routerpb.CommandErrorCode_COMMAND_ERROR_CODE_NOT_GRANTED:      {http.StatusForbidden, core.ErrNotGranted},
		routerpb.CommandErrorCode_COMMAND_ERROR_CODE_PROVIDER_REFUSED: {http.StatusBadGateway, whatsmeow.ErrServerReturnedError},
		routerpb.CommandErrorCode_COMMAND_ERROR_CODE_PROVIDER_ERROR:   {http.StatusBadGateway, nil},
	} {
		router, client := newRouter(t)
		router.refusal, router.status = &routerpb.CommandError{Code: code, Message: "o motivo"}, c.status
		_, err := client.SendMessage(t.Context(), testGroup, &waE2E.Message{Conversation: proto.String("oi")})
		if err == nil || !strings.Contains(err.Error(), "o motivo") {
			t.Errorf("%s deu %v", code, err)
		}
		for _, known := range []error{core.ErrNotGranted, whatsmeow.ErrServerReturnedError} {
			if errors.Is(err, known) != (known == c.is) {
				t.Errorf("%s é %v: %v", code, known, err)
			}
		}
		router.only()
	}
}

func TestAPinIsTriedAgainAfterARefusal(t *testing.T) {
	for name, c := range map[string]struct {
		refusals int
		want     error
	}{
		"mensagem ainda sendo guardada": {refusals: 1},
		"recusa de verdade":             {refusals: 2, want: whatsmeow.ErrServerReturnedError},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				router := &fakeRouter{t: t, status: http.StatusBadGateway}
				client := New(testConfig("http://zaporteiro.invalid"), newMemoryStore(), waLog.Noop)
				client.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
					router.refusal = nil
					if len(router.calls) < c.refusals {
						router.refusal = &routerpb.CommandError{Code: routerpb.CommandErrorCode_COMMAND_ERROR_CODE_PROVIDER_REFUSED}
					}
					recorder := httptest.NewRecorder()
					router.ServeHTTP(recorder, req)
					return recorder.Result(), nil
				})
				pin := &waE2E.Message{PinInChatMessage: &waE2E.PinInChatMessage{}}
				if _, err := client.SendMessage(t.Context(), testGroup, pin); !errors.Is(err, c.want) || len(router.calls) != 2 {
					t.Errorf("deu %v em %d tentativas", err, len(router.calls))
				}
			})
		})
	}
}

func TestARouterThatIsDownIsAnError(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	client := New(testConfig(server.URL), newMemoryStore(), waLog.Noop)
	if _, err := client.SendMessage(context.Background(), testGroup, &waE2E.Message{Conversation: proto.String("oi")}); err == nil {
		t.Error("esperava um erro")
	}
}
