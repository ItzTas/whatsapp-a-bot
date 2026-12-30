package zaporteiro

import (
	"maps"
	"reflect"
	"testing"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

var strangerLID = types.NewJID("100000000000009", types.HiddenUserServer)

func groupAnswer() *routerpb.GetGroupInfo_Result {
	return &routerpb.GetGroupInfo_Result{
		Chat:        &routerpb.Chat{Id: testGroup.String()},
		Subject:     "Amigos",
		Description: "Sobre nós",
		Participants: []*routerpb.Sender{
			{Id: alicePhone.String(), Lid: aliceLID.String()},
			{Id: bobPhone.String()},
			{Id: strangerLID.String()},
		},
		AdminIds:      []string{alicePhone.String(), bobPhone.String()},
		SuperAdminIds: []string{alicePhone.String()},
		Locked:        true,
	}
}

func groupWanted() *types.GroupInfo {
	return &types.GroupInfo{
		JID:         testGroup,
		GroupName:   types.GroupName{Name: "Amigos"},
		GroupTopic:  types.GroupTopic{Topic: "Sobre nós"},
		GroupLocked: types.GroupLocked{IsLocked: true},
		Participants: []types.GroupParticipant{
			{JID: aliceLID, LID: aliceLID, PhoneNumber: alicePhone, IsAdmin: true, IsSuperAdmin: true},
			{JID: bobPhone, PhoneNumber: bobPhone, IsAdmin: true},
			{JID: strangerLID, LID: strangerLID},
		},
	}
}

func (r *fakeRouter) checkPairs(t *testing.T) {
	t.Helper()
	if want := map[types.JID]types.JID{aliceLID: alicePhone}; !maps.Equal(r.store.pairs, want) {
		t.Errorf("pares = %v, esperava %v", r.store.pairs, want)
	}
}

func TestAGroupComesWithItsPeopleAndTheirRoles(t *testing.T) {
	router, client := newRouter(t)
	router.answers["get_group_info"] = &routerpb.CommandResult{Outcome: &routerpb.CommandResult_GetGroupInfo{GetGroupInfo: groupAnswer()}}
	group, err := client.GetGroupInfo(t.Context(), testGroup)
	if err != nil {
		t.Fatal(err)
	}
	if want := groupWanted(); !reflect.DeepEqual(group, want) {
		t.Errorf("grupo = %+v\nesperava = %+v", group, want)
	}
	if id := router.only().GetGetGroupInfo().GetChat().GetId(); id != testGroup.String() {
		t.Errorf("pediu o grupo %q", id)
	}
	router.checkPairs(t)
}

func TestTheGroupsOfTheAccountAreListed(t *testing.T) {
	router, client := newRouter(t)
	router.answers["list_groups"] = &routerpb.CommandResult{Outcome: &routerpb.CommandResult_ListGroups{
		ListGroups: &routerpb.ListGroups_Result{Groups: []*routerpb.GetGroupInfo_Result{groupAnswer()}},
	}}
	groups, err := client.GetJoinedGroups(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := []*types.GroupInfo{groupWanted()}; !reflect.DeepEqual(groups, want) {
		t.Errorf("grupos = %+v", groups)
	}
	router.checkPairs(t)
}

func TestChangingPeopleSaysWhoWasRefused(t *testing.T) {
	changes := []types.JID{aliceLID, bobPhone}
	for name, c := range map[string]struct {
		change   whatsmeow.ParticipantChange
		action   routerpb.ParticipantAction
		answered []*routerpb.UpdateParticipants_Participant
		want     []types.GroupParticipant
	}{
		"uma recusada, com o outro id na resposta": {
			change:   whatsmeow.ParticipantChangeRemove,
			action:   routerpb.ParticipantAction_PARTICIPANT_ACTION_REMOVE,
			answered: []*routerpb.UpdateParticipants_Participant{{Id: alicePhone.String()}, {Id: bobPhone.String(), Refused: true}},
			want:     []types.GroupParticipant{{JID: alicePhone}, {JID: bobPhone, Error: refusedParticipant}},
		},
		"resposta sem detalhes": {
			change: whatsmeow.ParticipantChangePromote,
			action: routerpb.ParticipantAction_PARTICIPANT_ACTION_PROMOTE,
			want:   []types.GroupParticipant{{JID: aliceLID}, {JID: bobPhone}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			router, client := newRouter(t)
			router.store.pairs[aliceLID] = alicePhone
			router.answers["update_participants"] = &routerpb.CommandResult{Outcome: &routerpb.CommandResult_UpdateParticipants{
				UpdateParticipants: &routerpb.UpdateParticipants_Result{Participants: c.answered},
			}}
			changed, err := client.UpdateGroupParticipants(t.Context(), testGroup, changes, c.change)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(changed, c.want) {
				t.Errorf("mudou %+v, esperava %+v", changed, c.want)
			}
			want := &routerpb.UpdateParticipants{
				Chat: &routerpb.Chat{Id: testGroup.String()}, Action: c.action, ParticipantIds: []string{alicePhone.String(), bobPhone.String()},
			}
			if got := router.only().GetUpdateParticipants(); !proto.Equal(got, want) {
				t.Errorf("comando = %v\nesperava = %v", got, want)
			}
		})
	}
}
