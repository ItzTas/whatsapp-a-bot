package zaporteiro

import (
	"context"
	"slices"

	"github.com/ItzTas/zaporteiro/sdk-go/routerpb"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
)

const refusedParticipant = 1

func (c *Client) GetGroupInfo(ctx context.Context, jid types.JID) (*types.GroupInfo, error) {
	result, err := c.run(ctx, &routerpb.Command{Kind: &routerpb.Command_GetGroupInfo{
		GetGroupInfo: &routerpb.GetGroupInfo{Chat: chatOf(jid)},
	}})
	if err != nil {
		return nil, err
	}
	group := groupOf(result.GetGetGroupInfo())
	c.rememberPairs(ctx, group.Participants)
	return group, nil
}

func (c *Client) GetJoinedGroups(ctx context.Context) ([]*types.GroupInfo, error) {
	result, err := c.run(ctx, &routerpb.Command{Kind: &routerpb.Command_ListGroups{ListGroups: &routerpb.ListGroups{}}})
	if err != nil {
		return nil, err
	}
	listed := result.GetListGroups().GetGroups()
	groups := make([]*types.GroupInfo, len(listed))
	var people []types.GroupParticipant
	for i, group := range listed {
		groups[i] = groupOf(group)
		people = append(people, groups[i].Participants...)
	}
	c.rememberPairs(ctx, people)
	return groups, nil
}

func (c *Client) UpdateGroupParticipants(ctx context.Context, jid types.JID, changes []types.JID, action whatsmeow.ParticipantChange) ([]types.GroupParticipant, error) {
	actions := map[whatsmeow.ParticipantChange]routerpb.ParticipantAction{
		whatsmeow.ParticipantChangeAdd:     routerpb.ParticipantAction_PARTICIPANT_ACTION_ADD,
		whatsmeow.ParticipantChangeRemove:  routerpb.ParticipantAction_PARTICIPANT_ACTION_REMOVE,
		whatsmeow.ParticipantChangePromote: routerpb.ParticipantAction_PARTICIPANT_ACTION_PROMOTE,
		whatsmeow.ParticipantChangeDemote:  routerpb.ParticipantAction_PARTICIPANT_ACTION_DEMOTE,
	}
	ids := make([]string, len(changes))
	accepted := make([]types.GroupParticipant, len(changes))
	for i, person := range changes {
		ids[i] = c.phoneOf(ctx, person.ToNonAD()).String()
		accepted[i] = types.GroupParticipant{JID: person}
	}
	result, err := c.run(ctx, &routerpb.Command{Kind: &routerpb.Command_UpdateParticipants{
		UpdateParticipants: &routerpb.UpdateParticipants{Chat: chatOf(jid), Action: actions[action], ParticipantIds: ids},
	}})
	if err != nil {
		return nil, err
	}
	answered := result.GetUpdateParticipants().GetParticipants()
	if len(answered) == 0 {
		return accepted, nil
	}
	changed := make([]types.GroupParticipant, len(answered))
	for i, person := range answered {
		changed[i].JID = parseJID(person.GetId())
		if person.GetRefused() {
			changed[i].Error = refusedParticipant
		}
	}
	return changed, nil
}

func groupOf(group *routerpb.GetGroupInfo_Result) *types.GroupInfo {
	people := make([]types.GroupParticipant, len(group.GetParticipants()))
	for i, person := range group.GetParticipants() {
		people[i] = participant(person)
		people[i].IsAdmin = slices.Contains(group.GetAdminIds(), person.GetId())
		people[i].IsSuperAdmin = slices.Contains(group.GetSuperAdminIds(), person.GetId())
	}
	return &types.GroupInfo{
		JID:          parseJID(group.GetChat().GetId()),
		GroupName:    types.GroupName{Name: group.GetSubject()},
		GroupTopic:   types.GroupTopic{Topic: group.GetDescription()},
		GroupLocked:  types.GroupLocked{IsLocked: group.GetLocked()},
		Participants: people,
	}
}

func participant(person *routerpb.Sender) types.GroupParticipant {
	id, lid := parseJID(person.GetId()), parseJID(person.GetLid())
	if id.Server == types.HiddenUserServer {
		return types.GroupParticipant{JID: id, LID: id}
	}
	if lid.IsEmpty() {
		return types.GroupParticipant{JID: id, PhoneNumber: id}
	}
	return types.GroupParticipant{JID: lid, LID: lid, PhoneNumber: id}
}

func (c *Client) rememberPairs(ctx context.Context, people []types.GroupParticipant) {
	pairs := make([]store.LIDMapping, len(people))
	for i, person := range people {
		pairs[i] = store.LIDMapping{LID: person.LID, PN: person.PhoneNumber}
	}
	if err := c.lids.PutManyLIDMappings(ctx, pairs); err != nil {
		c.log.Errorf("gravar os números de quem tá no grupo: %v", err)
	}
}
