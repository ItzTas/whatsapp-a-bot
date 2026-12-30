package zaporteiro

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/core"
)

const (
	callTimeout    = 2 * time.Minute
	uploadLifetime = 5 * time.Minute
)

type Config struct {
	URL     string
	Account string
	Token   string
	Number  string
}

type Client struct {
	account    string
	token      string
	number     string
	lids       store.LIDStore
	log        waLog.Logger
	http       *http.Client
	uploads    recent[[]byte]
	connection *connection
}

var _ core.Network = (*Client)(nil)

func New(config Config, lids store.LIDStore, log waLog.Logger) *Client {
	return &Client{
		account:    config.URL + "/v1/accounts/" + url.PathEscape(config.Account),
		token:      config.Token,
		number:     config.Number,
		lids:       lids,
		log:        log,
		http:       &http.Client{Timeout: callTimeout},
		uploads:    recent[[]byte]{lifetime: uploadLifetime},
		connection: newConnection(),
	}
}

func (c *Client) run(ctx context.Context, command *routerpb.Command) (*routerpb.CommandResult, error) {
	result := &routerpb.CommandResult{}
	return result, c.call(ctx, http.MethodPost, "/commands", command, result)
}

func (c *Client) call(ctx context.Context, method, path string, body, answer proto.Message) (err error) {
	encoded, err := protojson.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, c.account+path, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("falar com o zaporteiro: %w", err)
	}
	defer func() { err = errors.Join(err, resp.Body.Close()) }()
	received, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("ler a resposta do zaporteiro: %w", err)
	}
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return refusal(resp.StatusCode, received)
	}
	return lenient.Unmarshal(received, answer)
}

func refusal(status int, body []byte) error {
	answer := &routerpb.CommandError{}
	if err := lenient.Unmarshal(body, answer); err != nil {
		return fmt.Errorf("o zaporteiro respondeu %d", status)
	}
	causes := map[routerpb.CommandErrorCode]error{
		routerpb.CommandErrorCode_COMMAND_ERROR_CODE_NOT_GRANTED:      core.ErrNotGranted,
		routerpb.CommandErrorCode_COMMAND_ERROR_CODE_PROVIDER_REFUSED: whatsmeow.ErrServerReturnedError,
	}
	if cause, known := causes[answer.GetCode()]; known {
		return fmt.Errorf("%w: %s", cause, answer.GetMessage())
	}
	return fmt.Errorf("o zaporteiro recusou com %d: %s", status, answer.GetMessage())
}
