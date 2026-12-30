package main

import (
	"testing"

	"go.mau.fi/whatsmeow/types"

	"github.com/ItzTas/personal-projects/whatsapp-a-bot/internal/core"
)

func TestAnEditThatCannotTagShowsTheNames(t *testing.T) {
	b := newBench(t)
	ana := newPerson("Ana", "5511990000002")
	unnamed := newPerson("", "5511990000003")
	chat := b.group("Amigos", ana, unnamed)
	if _, _, err := b.bot.Client.Store.Contacts.PutPushName(b.ctx, ana.jid, ana.name); err != nil {
		t.Fatal(err)
	}

	board := mentionTag(ana) + " (rainha) ganhou de " + mentionTag(unnamed)
	if err := b.bot.EditMentions(b.ctx, chat, "PLACAR", board, []types.JID{ana.jid, unnamed.jid}); err != nil {
		t.Fatal(err)
	}
	edit := b.net.since(0)[0].message.GetEditedMessage().GetMessage().GetProtocolMessage()
	if edit.GetKey().GetID() != "PLACAR" {
		t.Errorf("editou %q", edit.GetKey().GetID())
	}
	if got, want := core.MessageText(edit.GetEditedMessage()), "Ana (rainha) ganhou de +"+unnamed.jid.User; got != want {
		t.Errorf("placar = %q, esperava %q", got, want)
	}
}
