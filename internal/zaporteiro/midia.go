package zaporteiro

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
)

const (
	maxSendMB    = 45
	maxSendBytes = maxSendMB << 20
)

var (
	errMediaGone   = errors.New("a mídia preparada pra envio não tá mais na memória")
	errMediaTooBig = fmt.Errorf("a mídia passa de %d MB", maxSendMB)
)

func (*Client) MaxSendMB() int64 {
	return maxSendMB
}

func (*Client) EditsKeepTags() bool {
	return false
}

func (c *Client) Upload(_ context.Context, plaintext []byte, _ whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	if len(plaintext) > maxSendBytes {
		return whatsmeow.UploadResponse{}, errMediaTooBig
	}
	reference := rand.Text()
	c.uploads.add(reference, plaintext)
	return whatsmeow.UploadResponse{DirectPath: reference, FileLength: uint64(len(plaintext))}, nil
}

func (c *Client) UploadReader(ctx context.Context, plaintext io.Reader, _ io.ReadWriteSeeker, kind whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	data, err := io.ReadAll(io.LimitReader(plaintext, maxSendBytes+1))
	if err != nil {
		return whatsmeow.UploadResponse{}, err
	}
	return c.Upload(ctx, data, kind)
}

func (c *Client) Download(ctx context.Context, media whatsmeow.DownloadableMessage) ([]byte, error) {
	result, err := c.run(ctx, &routerpb.Command{Kind: &routerpb.Command_DownloadMedia{
		DownloadMedia: &routerpb.DownloadMedia{MediaRef: media.GetDirectPath()},
	}})
	return result.GetDownloadMedia().GetData(), err
}

type outgoing struct {
	kind    routerpb.MediaKind
	caption string
	name    string
	gif     bool
	content interface {
		whatsmeow.DownloadableMessage
		GetMimetype() string
		GetContextInfo() *waE2E.ContextInfo
	}
}

func outgoingMedia(msg *waE2E.Message) (outgoing, bool) {
	if image := msg.GetImageMessage(); image != nil {
		return outgoing{kind: routerpb.MediaKind_MEDIA_KIND_IMAGE, content: image, caption: image.GetCaption()}, true
	}
	if video := msg.GetVideoMessage(); video != nil {
		return outgoing{kind: routerpb.MediaKind_MEDIA_KIND_VIDEO, content: video, caption: video.GetCaption(), gif: video.GetGifPlayback()}, true
	}
	if document := msg.GetDocumentMessage(); document != nil {
		return outgoing{kind: routerpb.MediaKind_MEDIA_KIND_DOCUMENT, content: document, caption: document.GetCaption(), name: document.GetFileName()}, true
	}
	if sticker := msg.GetStickerMessage(); sticker != nil {
		return outgoing{kind: routerpb.MediaKind_MEDIA_KIND_STICKER, content: sticker}, true
	}
	audio := msg.GetAudioMessage()
	if audio == nil {
		return outgoing{}, false
	}
	if audio.GetPTT() {
		return outgoing{kind: routerpb.MediaKind_MEDIA_KIND_VOICE_NOTE, content: audio}, true
	}
	return outgoing{kind: routerpb.MediaKind_MEDIA_KIND_AUDIO, content: audio}, true
}

func (c *Client) sendMedia(ctx context.Context, chat *routerpb.Chat, media outgoing) (*routerpb.SendMedia, error) {
	data, found := c.uploads.take(media.content.GetDirectPath())
	if !found {
		return nil, errMediaGone
	}
	reply := media.content.GetContextInfo()
	quoted, author := quote(reply)
	caption, mentions := c.tagByPhone(ctx, media.caption, reply)
	return &routerpb.SendMedia{
		Chat:            chat,
		Kind:            media.kind,
		MimeType:        media.content.GetMimetype(),
		Caption:         caption,
		FileName:        media.name,
		Data:            data,
		QuotedMessageId: quoted,
		QuotedSenderId:  author,
		Mentions:        mentions,
		Gif:             media.gif,
	}, nil
}
