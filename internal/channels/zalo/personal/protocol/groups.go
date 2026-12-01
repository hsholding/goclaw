package protocol

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// GroupMemberInfo is one member of a group with role flags.
type GroupMemberInfo struct {
	UserID      string `json:"userId"`
	DisplayName string `json:"displayName"`
	ZaloName    string `json:"zaloName,omitempty"`
	Avatar      string `json:"avatar,omitempty"`
	IsAdmin     bool   `json:"isAdmin"`
	IsCreator   bool   `json:"isCreator"`
}

// GroupDetail is the full roster of a group (zca-js fork getGroupMembersFull).
type GroupDetail struct {
	GroupID         string            `json:"groupId"`
	Name            string            `json:"name"`
	TotalMember     int               `json:"totalMember"`
	MissingProfiles int               `json:"missingProfiles"`
	Members         []GroupMemberInfo `json:"members"`
}

// groupInfoV2 is the subset of the getgi/v2 response GoClaw uses.
type groupInfoV2 struct {
	Name        string            `json:"name"`
	TotalMember int               `json:"totalMember"`
	CreatorID   json.RawMessage   `json:"creatorId"`
	AdminIDs    []json.RawMessage `json:"adminIds"`
	MemberIDs   []json.RawMessage `json:"memberIds"`
	CurrentMems []struct {
		ID          json.RawMessage `json:"id"`
		DName       string          `json:"dName"`
		DisplayName string          `json:"displayName"`
		ZaloName    string          `json:"zaloName"`
		Avatar      string          `json:"avatar"`
	} `json:"currentMems"`
}

// memberProfile is one entry of the social/group/members response.
type memberProfile struct {
	ID          json.RawMessage `json:"id"`
	DisplayName string          `json:"displayName"`
	ZaloName    string          `json:"zaloName"`
	Avatar      string          `json:"avatar"`
}

// memberProfileBatch is how many profiles are requested per call. The Ant CRM
// fork runs this endpoint at 100 per call in production.
const memberProfileBatch = 100

// normalizeUserID strips the "uid:" prefix and the "_<version>" suffix Zalo
// attaches to member IDs in some responses.
func normalizeUserID(v string) string {
	id := strings.TrimSpace(v)
	if len(id) >= 4 && strings.EqualFold(id[:4], "uid:") {
		id = id[4:]
	}
	if i := strings.IndexByte(id, '_'); i > 0 && isNumericID(id[:i]) {
		id = id[:i]
	}
	return id
}

// fetchGroupInfoV2 calls POST {group}/api/group/getgi/v2 with {grid}. This is
// the request shape of the zca-js fork, which returns the complete memberIds
// list in one call for groups the account belongs to.
func fetchGroupInfoV2(ctx context.Context, sess *Session, groupID string) (*groupInfoV2, error) {
	data, err := callAPI(ctx, sess, apiCall{
		Op: "group info", Service: "group", Path: "/api/group/getgi/v2",
		Method: http.MethodPost, Payload: map[string]any{"grid": groupID},
	})
	if err != nil {
		return nil, err
	}
	var info groupInfoV2
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("zalo_personal: parse group info: %w", err)
	}
	return &info, nil
}

// FetchMemberProfiles returns display info for the given user IDs via
// GET {profile}/api/social/group/members (zca-js getGroupMembersInfo).
// The result is keyed by normalised user ID; IDs Zalo omits are absent.
func FetchMemberProfiles(ctx context.Context, sess *Session, userIDs []string) (map[string]GroupMemberInfo, error) {
	out := make(map[string]GroupMemberInfo, len(userIDs))
	if len(userIDs) == 0 {
		return out, nil
	}
	versioned := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		id = normalizeUserID(id)
		if id == "" {
			continue
		}
		versioned = append(versioned, id+"_0")
	}
	data, err := callAPI(ctx, sess, apiCall{
		Op: "member profiles", Service: "profile", Path: "/api/social/group/members",
		Method: http.MethodGet, Payload: map[string]any{"friend_pversion_map": versioned},
	})
	if err != nil {
		return nil, err
	}
	var result struct {
		Profiles map[string]memberProfile `json:"profiles"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("zalo_personal: parse member profiles: %w", err)
	}
	for key, p := range result.Profiles {
		uid := normalizeUserID(rawJSONToDecimalString(p.ID))
		if uid == "" {
			uid = normalizeUserID(key)
		}
		if uid == "" {
			continue
		}
		out[uid] = GroupMemberInfo{UserID: uid, DisplayName: p.DisplayName, ZaloName: p.ZaloName, Avatar: p.Avatar}
	}
	return out, nil
}

// FetchGroupMembers returns the full member list of a group with names and
// admin/creator flags. A failed profile batch does not fail the call: those
// members are still returned with an empty name and counted in MissingProfiles.
func FetchGroupMembers(ctx context.Context, sess *Session, groupID string) (*GroupDetail, error) {
	info, err := fetchGroupInfoV2(ctx, sess, groupID)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{}, len(info.MemberIDs))
	ids := make([]string, 0, len(info.MemberIDs))
	add := func(raw string) {
		id := normalizeUserID(raw)
		if id == "" {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	for _, raw := range info.MemberIDs {
		add(rawJSONToDecimalString(raw))
	}

	profiles := make(map[string]GroupMemberInfo, len(ids))
	for _, m := range info.CurrentMems {
		uid := normalizeUserID(rawJSONToDecimalString(m.ID))
		if uid == "" {
			continue
		}
		name := m.DName
		if name == "" {
			name = m.DisplayName
		}
		profiles[uid] = GroupMemberInfo{UserID: uid, DisplayName: name, ZaloName: m.ZaloName, Avatar: m.Avatar}
		add(uid) // currentMems can carry members missing from memberIds
	}

	admins := make(map[string]struct{}, len(info.AdminIDs))
	for _, raw := range info.AdminIDs {
		if id := normalizeUserID(rawJSONToDecimalString(raw)); id != "" {
			admins[id] = struct{}{}
		}
	}
	creator := normalizeUserID(rawJSONToDecimalString(info.CreatorID))

	var missing []string
	for _, id := range ids {
		if _, ok := profiles[id]; !ok {
			missing = append(missing, id)
		}
	}
	missingProfiles := 0
	for i := 0; i < len(missing); i += memberProfileBatch {
		part := missing[i:min(i+memberProfileBatch, len(missing))]
		got, err := FetchMemberProfiles(ctx, sess, part)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			missingProfiles += len(part)
			continue
		}
		for uid, p := range got {
			profiles[uid] = p
		}
	}

	detail := &GroupDetail{
		GroupID:         groupID,
		Name:            info.Name,
		TotalMember:     info.TotalMember,
		MissingProfiles: missingProfiles,
		Members:         make([]GroupMemberInfo, 0, len(ids)),
	}
	if detail.TotalMember == 0 {
		detail.TotalMember = len(ids)
	}
	for _, id := range ids {
		m := profiles[id]
		m.UserID = id
		_, m.IsAdmin = admins[id]
		m.IsCreator = id == creator
		detail.Members = append(detail.Members, m)
	}
	return detail, nil
}

// FetchGroupName returns the display name of one group via getmg-v2.
func FetchGroupName(ctx context.Context, sess *Session, groupID string) (string, error) {
	groups, err := fetchGroupDetails(ctx, sess, map[string]string{groupID: "0"})
	if err != nil {
		return "", err
	}
	for _, g := range groups {
		if g.GroupID == groupID {
			return g.Name, nil
		}
	}
	return "", fmt.Errorf("zalo_personal: group %s not found", groupID)
}
