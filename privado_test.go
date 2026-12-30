package main

import (
	"crypto/sha256"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

const privateWait = 10 * time.Second

func (b *bench) eventually(what string, happened func() bool) {
	b.t.Helper()
	for deadline := time.Now().Add(privateWait); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if happened() {
			return
		}
	}
	b.t.Fatalf("esperei %s e não aconteceu: %s", privateWait, what)
}

func (b *bench) receives(chat types.JID, fragment string) sentMessage {
	b.t.Helper()
	var found sentMessage
	b.eventually("mensagem com "+fragment+" em "+chat.String(), func() bool {
		sent := b.net.since(0)
		i := slices.IndexFunc(sent, func(m sentMessage) bool { return m.chat == chat && strings.Contains(m.text(), fragment) })
		if i >= 0 {
			found = sent[i]
		}
		return i >= 0
	})
	return found
}

func (b *bench) whisper(from person, text, fragment string) {
	b.t.Helper()
	b.eventually("resposta com "+fragment+" pro "+text+" no privado", func() bool {
		return slices.ContainsFunc(b.say(from.jid, from, text), func(reply string) bool { return strings.Contains(reply, fragment) })
	})
}

func (b *bench) votePrivate(from person, poll sentMessage, option string) []string {
	b.t.Helper()
	options := poll.message.GetPollCreationMessage().GetOptions()
	i := slices.IndexFunc(options, func(o *waE2E.PollCreationMessage_Option) bool { return strings.HasPrefix(o.GetOptionName(), option) })
	if i < 0 {
		b.t.Fatalf("a enquete não tem a opção %q: %v", option, options)
	}
	hash := sha256.Sum256([]byte(options[i].GetOptionName()))
	vote, err := proto.Marshal(&waE2E.PollVoteMessage{SelectedOptions: [][]byte{hash[:]}})
	if err != nil {
		b.t.Fatal(err)
	}
	return b.deliver(from.jid, from, "voto em "+option, &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{
		PollCreationMessageKey: &waCommon.MessageKey{ID: proto.String(poll.id)},
		Vote:                   &waE2E.PollEncValue{EncPayload: vote},
	}})
}

func (b *bench) wantPrivate(history ...string) {
	b.t.Helper()
	b.eventually("histórico do privado "+strings.Join(history, ", "), func() bool { return slices.Equal(b.net.privateHistory(), history) })
}

func fourPeople() []person {
	return []person{
		newPerson("Ana", "5511990000002"), newPerson("Bia", "5511990000003"),
		newPerson("Caio", "5511990000004"), newPerson("Davi", "5511990000005"),
	}
}

func TestCityOpensThePrivateChatsUntilItEnds(t *testing.T) {
	b := newBench(t)
	people := fourPeople()
	chat := b.group("Galera", people...)
	b.setup(chat, "cidadedorme")
	for _, p := range people {
		b.say(chat, p, "!cidadedorme")
	}
	b.say(chat, people[0], "!cidadedorme começar")
	b.receives(chat, "A partida começou!")

	seats := map[string]int{}
	for seat, p := range people {
		brief := b.receives(p.jid, "*Você é").text()
		for _, role := range []string{"assassino", "médico", "detetive", "cidadão"} {
			if strings.Contains(strings.SplitN(brief, "\n", 2)[0], role) {
				seats[role] = seat
			}
		}
	}
	number := func(role string) string { return string(rune('1' + seats[role])) }
	assassin, doctor, detective := people[seats["assassino"]], people[seats["médico"]], people[seats["detetive"]]
	poll := b.receives(assassin.jid, "Noite 1")
	b.receives(doctor.jid, "Noite 1")
	b.receives(detective.jid, "Noite 1")
	b.wantPrivate("abriu")

	b.whisper(doctor, "!salvar "+number("médico"), "Anotado")
	b.restart()
	b.whisper(detective, number("assassino"), "Anotado")
	wantReply(t, b.votePrivate(assassin, poll, number("cidadão")+"."), "Anotado")
	b.receives(detective.jid, "assassino")
	b.receives(chat, "!votar")

	b.say(chat, doctor, "!votar "+number("assassino"))
	b.say(chat, detective, "!votar "+number("assassino"))
	b.wantPrivate("abriu")
	b.say(chat, assassin, "!votar ninguem")
	b.wantPrivate("abriu", "fechou")
}

func TestSpyOpensThePrivateChatsUntilItEnds(t *testing.T) {
	b := newBench(t)
	people := fourPeople()[:3]
	chat := b.group("Galera", people...)
	b.setup(chat, "jogos")
	for _, p := range people {
		b.say(chat, p, "!espiao")
	}
	b.say(chat, people[0], "!espiao começar")
	b.receives(chat, "Começou o espião!")
	b.wantPrivate("abriu")

	spy := people[slices.IndexFunc(people, func(p person) bool {
		return slices.ContainsFunc(b.net.since(0), func(m sentMessage) bool { return m.chat == p.jid && m.message.GetPollCreationMessage() != nil })
	})]
	wantReply(t, b.say(spy.jid, spy, "1"), "Chute anotado")
	b.wantPrivate("abriu", "fechou")
}

func TestTheAccountOwnerPlaysInTheChatWithThemself(t *testing.T) {
	b := newBench(t)
	self, ana := person{name: "Eu", jid: b.bot.Client.Store.GetJID().ToNonAD()}, fourPeople()[0]
	chat := b.group("Galera", self, ana)
	b.setup(chat, "jogos")
	b.say(chat, self, "!jokenpo "+mentionTag(ana), ana)
	b.receives(chat, mentionTag(ana))
	b.wantPrivate("abriu")

	wantReply(t, b.say(self.jid, self, "pedra"), "Anotado")
	wantSilence(t, b.say(ana.jid, self, "papel"))
	wantReply(t, b.say(ana.jid, ana, "papel"), "Anotado")
	b.receives(chat, "papel")
	b.wantPrivate("abriu", "fechou")
	wantSilence(t, b.say(self.jid, self, "tesoura"))
}

func TestTwoTruthsClosesThePrivateChatOnceTheStatementsArrive(t *testing.T) {
	b := newBench(t)
	ana := fourPeople()[0]
	chat := b.group("Galera", ana)
	b.setup(chat, "jogos")
	b.say(chat, ana, "!2verdades1mentira")
	b.receives(ana.jid, "2 verdades e 1 mentira")
	b.wantPrivate("abriu")

	wantReply(t, b.say(ana.jid, ana, "voei de balão | tenho um gato | gosto de café"), "Recebi!")
	b.wantPrivate("abriu", "fechou")
	b.receives(chat, "Qual é a mentira")
}

func TestAGameNeedsThePrivatePermissionOfTheGroup(t *testing.T) {
	people := fourPeople()
	for name, c := range map[string]struct {
		mode string
		play func(b *bench, chat types.JID)
	}{
		"cidadedorme": {mode: "cidadedorme", play: func(b *bench, chat types.JID) {
			for _, p := range people {
				b.say(chat, p, "!cidadedorme")
			}
			b.say(chat, people[0], "!cidadedorme começar")
		}},
		"espiao": {mode: "jogos", play: func(b *bench, chat types.JID) {
			for _, p := range people {
				b.say(chat, p, "!espiao")
			}
			b.say(chat, people[0], "!espiao começar")
		}},
		"jokenpo": {mode: "jogos", play: func(b *bench, chat types.JID) {
			b.say(chat, people[0], "!jokenpo "+mentionTag(people[1]), people[1])
		}},
		"2verdades1mentira": {mode: "jogos", play: func(b *bench, chat types.JID) { b.say(chat, people[0], "!2verdades1mentira") }},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.net.privateDenied = true
			chat := b.group("Galera", people...)
			b.setup(chat, c.mode)
			c.play(b, chat)
			b.receives(chat, "🔒 Esse grupo ainda não tem permissão pra jogo no privado")
		})
	}
}
