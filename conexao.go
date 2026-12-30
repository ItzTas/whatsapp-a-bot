package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/mdp/qrterminal/v3"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"

	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/core"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/zaporteiro"
)

const (
	eventsPath        = "/eventos"
	defaultListen     = ":9000"
	readHeaderTimeout = 5 * time.Second
	shutdownTimeout   = 10 * time.Second
	directMaxSendMB   = 1900
)

type connection struct {
	client  *whatsmeow.Client
	network core.Network
	start   func(ctx context.Context, b *core.Bot, end context.CancelCauseFunc) (stop func(), err error)
}

func openConnection(ctx context.Context, container *sqlstore.Container) (connection, error) {
	if os.Getenv("ZAPORTEIRO_URL") == "" {
		return directConnection(ctx, container)
	}
	return routedConnection(ctx, container)
}

func routedConnection(ctx context.Context, container *sqlstore.Container) (connection, error) {
	for _, name := range []string{"ZAPORTEIRO_CONTA", "ZAPORTEIRO_TOKEN", "ZAPORTEIRO_ASSINATURA"} {
		if os.Getenv(name) == "" {
			return connection{}, fmt.Errorf("falta o %s pra falar com o zaporteiro", name)
		}
	}
	router := zaporteiro.New(zaporteiro.Config{
		URL:     os.Getenv("ZAPORTEIRO_URL"),
		Account: os.Getenv("ZAPORTEIRO_CONTA"),
		Token:   os.Getenv("ZAPORTEIRO_TOKEN"),
		Number:  os.Getenv("BOT_NUMERO"),
	}, container.LIDMap, waLog.Stdout("Zaporteiro", "INFO", true))
	device, err := core.OfflineDevice(ctx, container, router.Identity)
	if err != nil {
		return connection{}, err
	}
	client := whatsmeow.NewClient(device, waLog.Stdout("Client", "INFO", true))
	start := func(ctx context.Context, b *core.Bot, end context.CancelCauseFunc) (func(), error) {
		receiver := zaporteiro.NewReceiver(os.Getenv("ZAPORTEIRO_ASSINATURA"), client, zaporteiro.Handlers{
			Message:    func(evt *events.Message) { b.HandleMessage(ctx, evt) },
			GroupInfo:  func(evt *events.GroupInfo) { b.HandleGroupInfo(ctx, evt) },
			Connection: router.SetConnected,
		})
		return listen(client.Log, receiver, end)
	}
	return connection{client: client, network: router, start: start}, nil
}

func listen(log waLog.Logger, receiver http.Handler, end context.CancelCauseFunc) (stop func(), err error) {
	listener, err := net.Listen("tcp", cmp.Or(os.Getenv("ESCUTA_ENDERECO"), defaultListen))
	if err != nil {
		return nil, fmt.Errorf("escutar o zaporteiro: %w", err)
	}
	mux := http.NewServeMux()
	mux.Handle("POST "+eventsPath, receiver)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: readHeaderTimeout}
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			end(fmt.Errorf("receber do zaporteiro: %w", err))
		}
	}()
	log.Infof("recebendo do zaporteiro em %s%s", listener.Addr(), eventsPath)
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			log.Warnf("parar de receber do zaporteiro: %v", err)
		}
	}, nil
}

type ownConnection struct {
	*whatsmeow.Client
}

func (ownConnection) MaxSendMB() int64 {
	return directMaxSendMB
}

func (ownConnection) EditsKeepTags() bool {
	return true
}

func (ownConnection) OpenPrivate(context.Context, string, types.JID, []types.JID, time.Duration) error {
	return nil
}

func (ownConnection) ClosePrivate(context.Context, string) error {
	return nil
}

func directConnection(ctx context.Context, container *sqlstore.Container) (connection, error) {
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		return connection{}, fmt.Errorf("ler dispositivo: %w", err)
	}
	client := whatsmeow.NewClient(device, waLog.Stdout("Client", "INFO", true))
	start := func(ctx context.Context, b *core.Bot, end context.CancelCauseFunc) (func(), error) {
		client.AddEventHandler(func(evt any) {
			switch evt := evt.(type) {
			case *events.Message:
				go b.HandleMessage(ctx, evt)
			case *events.GroupInfo:
				go b.HandleGroupInfo(ctx, evt)
			case *events.HistorySync:
				go b.RecordHistory(ctx, evt)
			case *events.LoggedOut:
				end(fmt.Errorf("sessão encerrada pelo WhatsApp (%s), reinicie para escanear um novo qr code", evt.Reason))
			}
		})
		return client.Disconnect, connect(ctx, client)
	}
	return connection{client: client, network: ownConnection{client}, start: start}, nil
}

func connect(ctx context.Context, client *whatsmeow.Client) error {
	if client.Store.ID != nil {
		return client.Connect()
	}

	qrChan, err := client.GetQRChannel(ctx)
	if err != nil {
		return fmt.Errorf("gerar qr code: %w", err)
	}
	if err := client.Connect(); err != nil {
		return err
	}
	for item := range qrChan {
		if item.Event == whatsmeow.QRChannelEventCode {
			qrterminal.GenerateHalfBlock(item.Code, qrterminal.L, os.Stdout)
			continue
		}
		if item != whatsmeow.QRChannelSuccess {
			return fmt.Errorf("login falhou: %s", item.Event)
		}
	}
	return nil
}
