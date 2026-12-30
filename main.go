package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"syscall"

	"github.com/joho/godotenv"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store/sqlstore"
	waLog "go.mau.fi/whatsmeow/util/log"

	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/ai"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/city"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/core"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/economy"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/games"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/jokes"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/llm"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/meters"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/moderation"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/romance"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/stats"
	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/utilities"
)

type module interface {
	Register()
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("ler .env: %w", err)
	}

	return serve(ctx)
}

func serve(ctx context.Context) (err error) {
	gifs, err := core.LoadGIFs()
	if err != nil {
		return fmt.Errorf("carregar gifs: %w", err)
	}

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return errors.New("falta o DATABASE_URL com o endereço do postgres")
	}

	container, err := sqlstore.New(ctx, "pgx", databaseURL, waLog.Stdout("Database", "WARN", true))
	if err != nil {
		return fmt.Errorf("abrir sessão: %w", err)
	}
	defer func() { err = errors.Join(err, container.Close()) }()
	link, err := openConnection(ctx, container)
	if err != nil {
		return err
	}

	messages, err := core.OpenMessageStore(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("abrir banco: %w", err)
	}
	defer func() { err = errors.Join(err, messages.Close()) }()

	assistant, err := llm.NewAssistantFromEnv()
	if err != nil {
		return fmt.Errorf("configurar IA: %w", err)
	}

	sessionCtx, endSession := context.WithCancelCause(ctx)
	defer endSession(nil)

	b, err := assemble(ctx, link.client, link.network, gifs, messages, assistant)
	if err != nil {
		return err
	}
	b.PrepareUpdate(sessionCtx)
	stop, err := link.start(sessionCtx, b, endSession)
	if err != nil {
		return err
	}
	defer stop()
	go b.RestoreGames(sessionCtx)
	b.StartJobs(sessionCtx)

	<-sessionCtx.Done()
	if ctx.Err() != nil {
		return nil
	}
	return context.Cause(sessionCtx)
}

func assemble(ctx context.Context, client *whatsmeow.Client, network core.Network, gifs map[string][]core.GIF, messages *core.MessageStore, assistant *llm.Assistant) (*core.Bot, error) {
	b := core.New(client, network, gifs, messages, assistant)
	econ, err := economy.New(ctx, b)
	if err != nil {
		return nil, err
	}
	rom := romance.New(b, econ)
	gms := games.New(b, econ)
	intelligence := ai.New(b, econ, gms, rom)
	modules := []module{
		rom,
		gms,
		city.New(b),
		meters.New(b, intelligence),
		stats.New(b, econ),
		jokes.New(b, econ, rom),
		econ,
		intelligence,
		moderation.New(b),
		utilities.New(b),
	}
	for _, m := range modules {
		m.Register()
	}
	return b, nil
}
