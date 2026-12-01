package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func init() {
	register("addGroupBlockedMember", "group", (*API).AddGroupBlockedMember)
	register("addGroupDeputy", "group", (*API).AddGroupDeputy)
	register("addUserToGroup", "group", (*API).AddUserToGroup)
	register("analyseGroup", "group", (*API).AnalyseGroup)
	register("changeGroupAvatar", "group", (*API).ChangeGroupAvatar)
	register("changeGroupName", "group", (*API).ChangeGroupName)
	register("changeGroupOwner", "group", (*API).ChangeGroupOwner)
	register("checkQuotaCommunityMember", "group", (*API).CheckQuotaCommunityMember)
	register("createGroup", "group", (*API).CreateGroup)
	register("deleteGroupInviteBox", "group", (*API).DeleteGroupInviteBox)
	register("disableGroupLink", "group", (*API).DisableGroupLink)
	register("disperseGroup", "group", (*API).DisperseGroup)
	register("enableGroupLink", "group", (*API).EnableGroupLink)
	register("getAllGroups", "group", (*API).GetAllGroups)
	register("getE2eeGroupList", "group", (*API).GetE2eeGroupList)
	register("getExtraGroupInfo", "group", (*API).GetExtraGroupInfo)
	register("getGroupBlockedMember", "group", (*API).GetGroupBlockedMember)
	register("getGroupChatHistory", "group", (*API).GetGroupChatHistory)
	register("getGroupCloudMessageJump", "group", (*API).GetGroupCloudMessageJump)
	register("getGroupCloudMessagePath", "group", (*API).GetGroupCloudMessagePath)
	register("getGroupHistoryLegacy", "group", (*API).GetGroupHistoryLegacy)
	register("getGroupInfo", "group", (*API).GetGroupInfo)
	register("getGroupInfoV2", "group", (*API).GetGroupInfoV2)
	register("getGroupInviteBoxInfo", "group", (*API).GetGroupInviteBoxInfo)
	register("getGroupInviteBoxList", "group", (*API).GetGroupInviteBoxList)
	register("getGroupLinkDetail", "group", (*API).GetGroupLinkDetail)
	register("getGroupLinkInfo", "group", (*API).GetGroupLinkInfo)
	register("getGroupListV3", "group", (*API).GetGroupListV3)
	register("getGroupMembersInfo", "group", (*API).GetGroupMembersInfo)
	register("getGroupMessageStatus", "group", (*API).GetGroupMessageStatus)
	register("getMultiGroupCloudMessages", "group", (*API).GetMultiGroupCloudMessages)
	register("getPendingGroupMembers", "group", (*API).GetPendingGroupMembers)
	register("getQuotaCommunity", "group", (*API).GetQuotaCommunity)
	register("getRelatedFriendGroup", "group", (*API).GetRelatedFriendGroup)
	register("inviteUserToGroups", "group", (*API).InviteUserToGroups)
	register("joinGroupInviteBox", "group", (*API).JoinGroupInviteBox)
	register("joinGroupLink", "group", (*API).JoinGroupLink)
	register("leaveGroup", "group", (*API).LeaveGroup)
	register("removeGroupBlockedMember", "group", (*API).RemoveGroupBlockedMember)
	register("removeGroupDeputy", "group", (*API).RemoveGroupDeputy)
	register("removeGroupTopic", "group", (*API).RemoveGroupTopic)
	register("removeUserFromGroup", "group", (*API).RemoveUserFromGroup)
	register("removeUserFromGroups", "group", (*API).RemoveUserFromGroups)
	register("reviewPendingMemberRequest", "group", (*API).ReviewPendingMemberRequest)
	register("updateGroupSettings", "group", (*API).UpdateGroupSettings)
	register("upgradeGroupToCommunity", "group", (*API).UpgradeGroupToCommunity)

	// Extras of the Ant CRM fork (not in @softtynet/zca-js).
	register("getGroupMembersFull", "group", (*API).GetGroupMembersFull)
	register("getGroupInfoLegacy", "group", (*API).GetGroupInfoLegacy)
}

// --- helpers (prefixed "group" to stay clear of the other domain files) ---

// groupFlexString is an ID that callers may pass as a JSON string or number;
// it is always sent as a string (JS String(x)).
type groupFlexString string

func (s *groupFlexString) UnmarshalJSON(data []byte) error {
	*s = groupFlexString(rawJSONToDecimalString(data))
	return nil
}

// groupIDList accepts one ID or a list of IDs, the Go form of the JS
// `if (!Array.isArray(x)) x = [x]` idiom.
type groupIDList []string

func (l *groupIDList) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		*l = nil
		return nil
	}
	if data[0] != '[' {
		*l = groupIDList{rawJSONToDecimalString(data)}
		return nil
	}
	var raws []json.RawMessage
	if err := json.Unmarshal(data, &raws); err != nil {
		return err
	}
	out := make(groupIDList, 0, len(raws))
	for _, r := range raws {
		out = append(out, rawJSONToDecimalString(r))
	}
	*l = out
	return nil
}

// strs returns a non-nil slice so it marshals as [] rather than null.
func (l groupIDList) strs() []string {
	out := make([]string, len(l))
	copy(out, l)
	return out
}

// groupJSONNull is an explicit JSON null that survives compact(), for keys
// zca-js sends as `null` (as opposed to undefined keys, which are omitted).
var groupJSONNull = json.RawMessage("null")

func groupIntOr(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

func groupBoolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// groupStripG removes the leading "g" some callers keep on group IDs.
func groupStripG(id string) string { return strings.TrimPrefix(id, "g") }

func groupStripGAll(ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = groupStripG(id)
	}
	return out
}

// groupRawSet reports whether an optional raw JSON param was provided
// (JS: value !== undefined && value !== null).
func groupRawSet(r json.RawMessage) bool {
	r = bytes.TrimSpace(r)
	return len(r) > 0 && !bytes.Equal(r, []byte("null"))
}

// groupRawOrNil converts an optional raw param into a payload value, nil
// (dropped) when absent.
func groupRawOrNil(r json.RawMessage) any {
	if !groupRawSet(r) {
		return nil
	}
	return r
}

func groupDecode(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep 64-bit IDs intact
	return dec.Decode(v)
}

// groupUnwrapString handles endpoints whose `data` is itself a JSON string
// (JS: `if (typeof data === "string") data = JSON.parse(data)`).
func groupUnwrapString(raw Raw) Raw {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '"' {
		return raw
	}
	var s string
	if err := json.Unmarshal(t, &s); err != nil || !json.Valid([]byte(s)) {
		return raw
	}
	return Raw(s)
}

// groupObject decodes raw as a JSON object keeping the values raw; nil when
// raw is not an object.
func groupObject(raw Raw) map[string]json.RawMessage {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(t, &m); err != nil {
		return nil
	}
	return m
}

// groupArray decodes raw as a JSON array; ok is false when it is not one.
func groupArray(raw json.RawMessage) ([]json.RawMessage, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '[' {
		return nil, false
	}
	var a []json.RawMessage
	if err := json.Unmarshal(t, &a); err != nil {
		return nil, false
	}
	if a == nil {
		a = []json.RawMessage{}
	}
	return a, true
}

// groupTruthy is JS truthiness of a raw JSON value.
func groupTruthy(raw json.RawMessage) bool {
	switch s := string(bytes.TrimSpace(raw)); s {
	case "", "null", "false", "0", `""`, "0.0", "-0":
		return false
	default:
		return true
	}
}

func groupAnyString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	default:
		return fmt.Sprint(x)
	}
}

// groupWrapMessages mirrors `new GroupMessage(ctx.uid, data)` of zca-js for
// each raw message: {type: 1, data, threadId, isSelf}, with uidFrom "0"
// replaced by the own UID and quote.ownerId stringified.
func groupWrapMessages(uid string, raws []json.RawMessage) []any {
	out := make([]any, 0, len(raws))
	for _, r := range raws {
		var m map[string]any
		if err := groupDecode(r, &m); err != nil || m == nil {
			out = append(out, map[string]any{"type": int(ThreadTypeGroup), "data": r, "isSelf": false})
			continue
		}
		isSelf := groupAnyString(m["uidFrom"]) == "0"
		threadID := m["idTo"]
		if isSelf {
			m["uidFrom"] = uid
		}
		if q, ok := m["quote"].(map[string]any); ok {
			q["ownerId"] = groupAnyString(q["ownerId"])
		}
		out = append(out, map[string]any{
			"type": int(ThreadTypeGroup), "data": m, "threadId": threadID, "isSelf": isSelf,
		})
	}
	return out
}

// groupWithMessages returns page with its groupMsgs replaced by msgs.
func groupWithMessages(page map[string]json.RawMessage, msgs []any, extra map[string]any) (Raw, error) {
	out := make(map[string]any, len(page)+1+len(extra))
	for k, v := range page {
		out[k] = v
	}
	out["groupMsgs"] = msgs
	for k, v := range extra {
		out[k] = v
	}
	return json.Marshal(out)
}

// groupMembersCall is the shared shape {grid, members[, imei]} used by the
// deputy / blocked-member / kick endpoints.
func (a *API) groupMembersCall(ctx context.Context, op, method, path string, members groupIDList, groupID string, withIMEI bool) (Raw, error) {
	payload := map[string]any{"grid": groupID, "members": members.strs()}
	if withIMEI {
		payload["imei"] = a.sess.IMEI
	}
	return a.do(ctx, req{Op: op, Service: "group", Path: path, Method: method, Payload: payload})
}

// --- APIs ---

// GroupMembersParams is the common (memberId, groupId) argument pair.
// memberId accepts one ID or a list.
type GroupMembersParams struct {
	MemberID groupIDList `json:"memberId"`
	GroupID  string      `json:"groupId"`
}

type AddGroupBlockedMemberParams = GroupMembersParams

// AddGroupBlockedMember ports zca-js group.addGroupBlockedMember.
// GET {group}/api/group/blockedmems/add
func (a *API) AddGroupBlockedMember(ctx context.Context, p AddGroupBlockedMemberParams) (Raw, error) {
	return a.groupMembersCall(ctx, "addGroupBlockedMember", http.MethodGet, "/api/group/blockedmems/add", p.MemberID, p.GroupID, false)
}

type AddGroupDeputyParams = GroupMembersParams

// AddGroupDeputy ports zca-js group.addGroupDeputy.
// GET {group}/api/group/admins/add
func (a *API) AddGroupDeputy(ctx context.Context, p AddGroupDeputyParams) (Raw, error) {
	return a.groupMembersCall(ctx, "addGroupDeputy", http.MethodGet, "/api/group/admins/add", p.MemberID, p.GroupID, true)
}

type AddUserToGroupParams = GroupMembersParams

// AddUserToGroup ports zca-js group.addUserToGroup.
// POST {group}/api/group/invite/v2
func (a *API) AddUserToGroup(ctx context.Context, p AddUserToGroupParams) (Raw, error) {
	types := make([]int, len(p.MemberID))
	for i := range types {
		types[i] = -1
	}
	return a.post(ctx, "addUserToGroup", "group", "/api/group/invite/v2", map[string]any{
		"grid":        p.GroupID,
		"members":     p.MemberID.strs(),
		"memberTypes": types,
		"imei":        a.sess.IMEI,
		"clientLang":  a.sess.Language,
	})
}

type AnalyseGroupParams struct {
	GroupID string `json:"groupId"`
}

// AnalyseGroup ports zca-js group.analyseGroup.
// GET {group}/api/group/analyse (Zalo PC cmd 12407)
func (a *API) AnalyseGroup(ctx context.Context, p AnalyseGroupParams) (Raw, error) {
	if p.GroupID == "" {
		return nil, fmt.Errorf("zalo_personal: analyseGroup: missing groupId")
	}
	return a.get(ctx, "analyseGroup", "group", "/api/group/analyse", map[string]any{"grid": groupStripG(p.GroupID)})
}

type ChangeGroupAvatarParams struct {
	// FilePath is the image file to upload. AvatarSource is the zca-js
	// argument name and is accepted as an alias (file path only).
	FilePath     string `json:"filePath"`
	AvatarSource string `json:"avatarSource"`
	GroupID      string `json:"groupId"`
}

// ChangeGroupAvatar ports zca-js group.changeGroupAvatar.
// POST {file}/api/group/upavatar (multipart field "fileContent", params in query)
//
// The image dimensions are read with the standard image package instead of
// the user-supplied imageMetadataGetter of zca-js; like JS, 1080 is used when
// a dimension is unknown.
func (a *API) ChangeGroupAvatar(ctx context.Context, p ChangeGroupAvatarParams) (Raw, error) {
	path := p.FilePath
	if path == "" {
		path = p.AvatarSource
	}
	if path == "" {
		return nil, fmt.Errorf("zalo_personal: changeGroupAvatar: missing filePath")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: changeGroupAvatar: %w", err)
	}
	width, height := 1080, 1080
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		if cfg.Width > 0 {
			width = cfg.Width
		}
		if cfg.Height > 0 {
			height = cfg.Height
		}
	}
	return a.doUpload(ctx, upload{
		Op: "changeGroupAvatar", Service: "file", Path: "/api/group/upavatar",
		Payload: map[string]any{
			"grid":       p.GroupID,
			"avatarSize": 120,
			// getFullTimeFromMillisecond: "HH:MM DD/MM/YYYY" in local time.
			"clientId":     "g" + p.GroupID + time.Now().Format("15:04 02/01/2006"),
			"imei":         a.sess.IMEI,
			"originWidth":  width,
			"originHeight": height,
		},
		FieldName: "fileContent", FileName: "blob", MimeType: "image/jpeg", Data: data,
	})
}

type ChangeGroupNameParams struct {
	Name    string `json:"name"`
	GroupID string `json:"groupId"`
}

// ChangeGroupName ports zca-js group.changeGroupName.
// POST {group}/api/group/updateinfo
func (a *API) ChangeGroupName(ctx context.Context, p ChangeGroupNameParams) (Raw, error) {
	name := p.Name
	if name == "" {
		name = strconv.FormatInt(time.Now().UnixMilli(), 10)
	}
	return a.post(ctx, "changeGroupName", "group", "/api/group/updateinfo", map[string]any{
		"grid": p.GroupID, "gname": name, "imei": a.sess.IMEI,
	})
}

type ChangeGroupOwnerParams struct {
	MemberID string `json:"memberId"`
	GroupID  string `json:"groupId"`
}

// ChangeGroupOwner ports zca-js group.changeGroupOwner.
// GET {group}/api/group/change-owner
func (a *API) ChangeGroupOwner(ctx context.Context, p ChangeGroupOwnerParams) (Raw, error) {
	return a.get(ctx, "changeGroupOwner", "group", "/api/group/change-owner", map[string]any{
		"grid": p.GroupID, "newAdminId": p.MemberID, "imei": a.sess.IMEI, "language": a.sess.Language,
	})
}

type CheckQuotaCommunityMemberParams struct {
	GroupID string          `json:"groupId"`
	UID     groupFlexString `json:"uid"`
}

// CheckQuotaCommunityMember ports zca-js group.checkQuotaCommunityMember.
// GET {group}/api/group/quota/members-comm (Zalo PC cmd 12182)
func (a *API) CheckQuotaCommunityMember(ctx context.Context, p CheckQuotaCommunityMemberParams) (Raw, error) {
	if p.GroupID == "" {
		return nil, fmt.Errorf("zalo_personal: checkQuotaCommunityMember: missing groupId")
	}
	if p.UID == "" {
		return nil, fmt.Errorf("zalo_personal: checkQuotaCommunityMember: missing uid")
	}
	lang := a.sess.Language
	if lang == "" {
		lang = "vi"
	}
	return a.get(ctx, "checkQuotaCommunityMember", "group", "/api/group/quota/members-comm", map[string]any{
		"language": lang, "grId": groupStripG(p.GroupID), "uid": string(p.UID),
	})
}

type CreateGroupParams struct {
	Name    string   `json:"name"`
	Members []string `json:"members"`
	// AvatarSource / AvatarPath: optional image file path for the new group.
	AvatarSource string `json:"avatarSource"`
	AvatarPath   string `json:"avatarPath"`
}

// CreateGroup ports zca-js group.createGroup.
// POST {group}/api/group/create/v2 (params in the QUERY string, empty body)
//
// As in JS, when an avatar path is given the avatar is uploaded afterwards
// with ChangeGroupAvatar and a failure of that step is ignored.
func (a *API) CreateGroup(ctx context.Context, p CreateGroupParams) (Raw, error) {
	if len(p.Members) == 0 {
		return nil, fmt.Errorf("zalo_personal: createGroup: group must have at least one member")
	}
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	now := time.Now().UnixMilli()
	types := make([]int, len(p.Members))
	for i := range types {
		types[i] = -1
	}
	payload := map[string]any{
		"clientId":     now,
		"gname":        strconv.FormatInt(now, 10),
		"gdesc":        groupJSONNull,
		"members":      p.Members,
		"membersTypes": types,
		"nameChanged":  0,
		"createLink":   1,
		"clientLang":   a.sess.Language,
		"imei":         a.sess.IMEI,
		"zsource":      601,
	}
	if p.Name != "" {
		payload["gname"] = p.Name
		payload["nameChanged"] = 1
	}
	enc, err := encryptPayload(a.sess, payload)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: encrypt createGroup payload: %w", err)
	}
	data, err := a.do(ctx, req{
		Op: "createGroup", Service: "group", Path: "/api/group/create/v2", Method: http.MethodPost,
		NoParams: true, Query: map[string]any{"params": enc},
	})
	if err != nil {
		return nil, err
	}
	avatar := p.AvatarSource
	if avatar == "" {
		avatar = p.AvatarPath
	}
	if avatar != "" {
		var created struct {
			GroupID json.RawMessage `json:"groupId"`
		}
		if json.Unmarshal(data, &created) == nil {
			if gid := rawJSONToDecimalString(created.GroupID); gid != "" {
				_, _ = a.ChangeGroupAvatar(ctx, ChangeGroupAvatarParams{FilePath: avatar, GroupID: gid})
			}
		}
	}
	return data, nil
}

type DeleteGroupInviteBoxParams struct {
	GroupID           groupIDList `json:"groupId"` // one ID or a list
	BlockFutureInvite bool        `json:"blockFutureInvite"`
}

// DeleteGroupInviteBox ports zca-js group.deleteGroupInviteBox.
// GET {group}/api/group/inv-box/mdel-inv
func (a *API) DeleteGroupInviteBox(ctx context.Context, p DeleteGroupInviteBoxParams) (Raw, error) {
	inv := make([]map[string]string, 0, len(p.GroupID))
	for _, id := range p.GroupID {
		inv = append(inv, map[string]string{"grid": id})
	}
	return a.get(ctx, "deleteGroupInviteBox", "group", "/api/group/inv-box/mdel-inv", map[string]any{
		"invitations": jsonString(inv), "block": groupBoolInt(p.BlockFutureInvite),
	})
}

// GroupIDParams is the argument of the APIs that take only a group ID.
type GroupIDParams struct {
	GroupID string `json:"groupId"`
}

type DisableGroupLinkParams = GroupIDParams

// DisableGroupLink ports zca-js group.disableGroupLink.
// GET {group}/api/group/link/disable
func (a *API) DisableGroupLink(ctx context.Context, p DisableGroupLinkParams) (Raw, error) {
	return a.get(ctx, "disableGroupLink", "group", "/api/group/link/disable", map[string]any{"grid": p.GroupID})
}

type DisperseGroupParams = GroupIDParams

// DisperseGroup ports zca-js group.disperseGroup.
// POST {group}/api/group/disperse
func (a *API) DisperseGroup(ctx context.Context, p DisperseGroupParams) (Raw, error) {
	return a.post(ctx, "disperseGroup", "group", "/api/group/disperse", map[string]any{"grid": p.GroupID, "imei": a.sess.IMEI})
}

type EnableGroupLinkParams = GroupIDParams

// EnableGroupLink ports zca-js group.enableGroupLink.
// GET {group}/api/group/link/new
func (a *API) EnableGroupLink(ctx context.Context, p EnableGroupLinkParams) (Raw, error) {
	return a.get(ctx, "enableGroupLink", "group", "/api/group/link/new", map[string]any{"grid": p.GroupID, "imei": a.sess.IMEI})
}

type GetAllGroupsParams struct{}

// GetAllGroups ports zca-js group.getAllGroups.
// GET {group_poll}/api/group/getlg/v4 (no params)
//
// Returns the raw response ({version, gridVerMap, ...}); the package function
// fetchGroupIDs returns only the gridVerMap.
func (a *API) GetAllGroups(ctx context.Context, _ GetAllGroupsParams) (Raw, error) {
	return a.do(ctx, req{Op: "getAllGroups", Service: "group_poll", Path: "/api/group/getlg/v4", Method: http.MethodGet, NoParams: true})
}

type GetE2eeGroupListParams struct{}

// GetE2eeGroupList ports zca-js group.getE2eeGroupList.
// GET {group}/api/group/getlg/e2ee (no params; Zalo PC cmd 12146)
func (a *API) GetE2eeGroupList(ctx context.Context, _ GetE2eeGroupListParams) (Raw, error) {
	return a.do(ctx, req{Op: "getE2eeGroupList", Service: "group", Path: "/api/group/getlg/e2ee", Method: http.MethodGet, NoParams: true})
}

type GetExtraGroupInfoParams struct {
	GroupIDs []string `json:"groupIds"`
}

// GetExtraGroupInfo ports zca-js group.getExtraGroupInfo.
// POST {group}/api/group/userctx/multiget (Zalo PC cmd 12607)
//
// Like JS, an empty list makes no request and returns {}.
func (a *API) GetExtraGroupInfo(ctx context.Context, p GetExtraGroupInfoParams) (Raw, error) {
	if len(p.GroupIDs) == 0 {
		return Raw(`{}`), nil
	}
	return a.post(ctx, "getExtraGroupInfo", "group", "/api/group/userctx/multiget", map[string]any{
		"grids": groupStripGAll(p.GroupIDs), "imei": a.sess.IMEI,
	})
}

type GetGroupBlockedMemberParams struct {
	Page    *int   `json:"page"`  // default 1
	Count   *int   `json:"count"` // default 50
	GroupID string `json:"groupId"`
}

// GetGroupBlockedMember ports zca-js group.getGroupBlockedMember.
// GET {group}/api/group/blockedmems/list
//
// The JS `payload` object ({page, count}) is flattened into the params.
func (a *API) GetGroupBlockedMember(ctx context.Context, p GetGroupBlockedMemberParams) (Raw, error) {
	return a.get(ctx, "getGroupBlockedMember", "group", "/api/group/blockedmems/list", map[string]any{
		"grid": p.GroupID, "page": groupIntOr(p.Page, 1), "count": groupIntOr(p.Count, 50), "imei": a.sess.IMEI,
	})
}

type GetGroupChatHistoryParams struct {
	GroupID        string            `json:"groupId"`
	Count          *int              `json:"count"`          // messages wanted, default 50
	MaxPages       *int              `json:"maxPages"`       // default max(10, ceil(count/50)+2)
	UseOldEndpoint bool              `json:"useOldEndpoint"` // /api/cm/getoldv2 instead of getrecentv2
	MsgIDs         []json.RawMessage `json:"msgIds"`         // default []
	Src            *int              `json:"src"`            // default 3
	Cursor         json.RawMessage   `json:"cursor"`         // globalMsgId to start from (string or number), default 0
	IsOA           bool              `json:"isOA"`
}

// groupCursor mimics what zca-js sends back as the next globalMsgId: its
// response parser turns large integer IDs into strings, short ones stay
// numbers.
func groupCursor(raw json.RawMessage) any {
	t := bytes.TrimSpace(raw)
	if len(t) > 15 && t[0] != '"' {
		if _, err := strconv.ParseUint(string(t), 10, 64); err == nil {
			return string(t)
		}
	}
	return json.RawMessage(t)
}

// GetGroupChatHistory ports zca-js group.getGroupChatHistory (softty: Zalo
// Cloud Message).
// GET {group_cloud_message}/api/cm/getrecentv2 (Zalo PC cmd 12506) or
// GET {group_cloud_message}/api/cm/getoldv2 (cmd 12507), query nretry=0
//
// The fork's endpoint ({group}/api/group/history) is dead in production, so
// the softty implementation is the one ported: pages of up to 50 messages are
// requested until `count` messages are collected, hasMore is false or the
// cursor stops moving; messages are de-duplicated by msgId. The result is the
// last page with groupMsgs replaced by all collected messages (each wrapped
// like a zca-js GroupMessage: {type, data, threadId, isSelf}) plus nextCursor
// (the last page's lastMsgId) to continue from.
func (a *API) GetGroupChatHistory(ctx context.Context, p GetGroupChatHistoryParams) (Raw, error) {
	if p.GroupID == "" {
		return nil, fmt.Errorf("zalo_personal: getGroupChatHistory: missing groupId")
	}
	groupID := groupStripG(p.GroupID)
	requested := max(groupIntOr(p.Count, 50), 1)
	maxPages := max(10, (requested+49)/50+2)
	if p.MaxPages != nil {
		maxPages = *p.MaxPages
	}
	path := "/api/cm/getrecentv2"
	if p.UseOldEndpoint {
		path = "/api/cm/getoldv2"
	}
	msgIDs := p.MsgIDs
	if msgIDs == nil {
		msgIDs = []json.RawMessage{}
	}
	src := groupIntOr(p.Src, 3)

	var cursor any = 0
	cursorStr := "0"
	if groupRawSet(p.Cursor) {
		cursor = json.RawMessage(bytes.TrimSpace(p.Cursor))
		cursorStr = rawJSONToDecimalString(p.Cursor)
	}

	var (
		messages []json.RawMessage
		seen     = map[string]struct{}{}
		lastPage map[string]json.RawMessage
	)
	for pages := 0; len(messages) < requested && pages < maxPages; pages++ {
		payload := map[string]any{
			"groupId":     groupID,
			"globalMsgId": cursor,
			"count":       min(50, requested-len(messages)),
			"msgIds":      msgIDs,
			"imei":        a.sess.IMEI,
			"src":         src,
		}
		if p.IsOA {
			payload["isOA"] = 1
		}
		data, err := a.do(ctx, req{
			Op: "getGroupChatHistory", Service: "group_cloud_message", Path: path, Method: http.MethodGet,
			Payload: payload, Query: map[string]any{"nretry": 0},
		})
		if err != nil {
			return nil, err
		}
		lastPage = groupObject(groupUnwrapString(data))
		if lastPage == nil {
			break
		}
		rawMsgs, ok := groupArray(lastPage["groupMsgs"])
		if !ok {
			break
		}
		for _, rm := range rawMsgs {
			if len(messages) >= requested {
				break
			}
			var ids struct {
				MsgID    json.RawMessage `json:"msgId"`
				CliMsgID json.RawMessage `json:"cliMsgId"`
			}
			_ = json.Unmarshal(rm, &ids)
			key := rawJSONToDecimalString(ids.MsgID)
			if !groupRawSet(ids.MsgID) {
				key = rawJSONToDecimalString(ids.CliMsgID)
			}
			if key != "" {
				if _, dup := seen[key]; dup {
					continue
				}
				seen[key] = struct{}{}
			}
			messages = append(messages, rm)
		}
		next := lastPage["lastMsgId"]
		nextStr := rawJSONToDecimalString(next)
		if !groupTruthy(lastPage["hasMore"]) || !groupTruthy(next) || nextStr == cursorStr {
			break
		}
		cursor, cursorStr = groupCursor(next), nextStr
	}

	var extra map[string]any
	if next, ok := lastPage["lastMsgId"]; ok {
		extra = map[string]any{"nextCursor": next}
	}
	return groupWithMessages(lastPage, groupWrapMessages(a.sess.UID, messages), extra)
}

type GetGroupCloudMessageJumpParams struct {
	GroupID     string            `json:"groupId"`
	GlobalMsgID groupFlexString   `json:"globalMsgId"`
	Count       *int              `json:"count"`   // default 20, clamped to 1..50
	MsgJump     *int              `json:"msgJump"` // default 1
	MsgIDs      []json.RawMessage `json:"msgIds"`  // default []
}

// GetGroupCloudMessageJump ports zca-js group.getGroupCloudMessageJump.
// GET {group_cloud_message}/api/cm/rgetv2, query nretry=0 (Zalo PC cmd 12508)
//
// As in JS, groupMsgs are wrapped like zca-js GroupMessage objects.
func (a *API) GetGroupCloudMessageJump(ctx context.Context, p GetGroupCloudMessageJumpParams) (Raw, error) {
	if p.GroupID == "" {
		return nil, fmt.Errorf("zalo_personal: getGroupCloudMessageJump: missing groupId")
	}
	msgIDs := p.MsgIDs
	if msgIDs == nil {
		msgIDs = []json.RawMessage{}
	}
	data, err := a.do(ctx, req{
		Op: "getGroupCloudMessageJump", Service: "group_cloud_message", Path: "/api/cm/rgetv2", Method: http.MethodGet,
		Payload: map[string]any{
			"groupId":     groupStripG(p.GroupID),
			"globalMsgId": string(p.GlobalMsgID),
			"count":       min(max(groupIntOr(p.Count, 20), 1), 50),
			"msgJump":     groupIntOr(p.MsgJump, 1),
			"msgIds":      msgIDs,
			"src":         3,
		},
		Query: map[string]any{"nretry": 0},
	})
	if err != nil {
		return nil, err
	}
	page := groupObject(groupUnwrapString(data))
	rawMsgs, _ := groupArray(page["groupMsgs"])
	return groupWithMessages(page, groupWrapMessages(a.sess.UID, rawMsgs), nil)
}

type GetGroupCloudMessagePathParams struct {
	GroupID      string          `json:"groupId"`
	GlobalMsgID  json.RawMessage `json:"globalMsgId"` // string or number, sent as given
	Count        *int            `json:"count"`       // default 50
	Reverse      json.RawMessage `json:"reverse"`     // bool or number, default 0
	RGlobalMsgID json.RawMessage `json:"rGlobalMsgId"`
	ROwnerID     json.RawMessage `json:"rOwnerId"`
	RClientMsgID json.RawMessage `json:"rClientMsgId"`
}

// GetGroupCloudMessagePath ports zca-js group.getGroupCloudMessagePath.
// GET {group_cloud_message}/api/cm/getpath, query nretry=0 (Zalo PC cmd 12504)
//
// As in JS, groupMsgs are wrapped like zca-js GroupMessage objects.
func (a *API) GetGroupCloudMessagePath(ctx context.Context, p GetGroupCloudMessagePathParams) (Raw, error) {
	if p.GroupID == "" {
		return nil, fmt.Errorf("zalo_personal: getGroupCloudMessagePath: missing groupId")
	}
	var reverse any = 0
	switch r := string(bytes.TrimSpace(p.Reverse)); r {
	case "", "null":
	case "true":
		reverse = 1
	case "false":
		reverse = 0
	default:
		reverse = json.RawMessage(r)
	}
	payload := map[string]any{
		"groupId":     groupStripG(p.GroupID),
		"globalMsgId": groupRawOrNil(p.GlobalMsgID),
		"count":       groupIntOr(p.Count, 50),
		"reverse":     reverse,
	}
	if groupRawSet(p.RGlobalMsgID) && groupTruthy(p.ROwnerID) {
		payload["rGlobalMsgId"] = p.RGlobalMsgID
		payload["rOwnerId"] = p.ROwnerID
		payload["rClientMsgId"] = groupRawOrNil(p.RClientMsgID)
	}
	data, err := a.do(ctx, req{
		Op: "getGroupCloudMessagePath", Service: "group_cloud_message", Path: "/api/cm/getpath", Method: http.MethodGet,
		Payload: payload, Query: map[string]any{"nretry": 0},
	})
	if err != nil {
		return nil, err
	}
	page := groupObject(groupUnwrapString(data))
	rawMsgs, _ := groupArray(page["groupMsgs"])
	return groupWithMessages(page, groupWrapMessages(a.sess.UID, rawMsgs), nil)
}

type GetGroupHistoryLegacyParams struct {
	GroupID string `json:"groupId"`
	Count   *int   `json:"count"` // default 20
}

// GetGroupHistoryLegacy ports zca-js group.getGroupHistoryLegacy.
// GET {group}/api/group/history (Zalo PC cmd 11240)
//
// This is the endpoint the fork's getGroupChatHistory used; it is reported
// dead in production — prefer GetGroupChatHistory. The JS response
// normalisation is kept: the result always carries groupMsgs (wrapped like
// zca-js GroupMessage objects) when the server returns a message list.
func (a *API) GetGroupHistoryLegacy(ctx context.Context, p GetGroupHistoryLegacyParams) (Raw, error) {
	if p.GroupID == "" {
		return nil, fmt.Errorf("zalo_personal: getGroupHistoryLegacy: missing groupId")
	}
	data, err := a.get(ctx, "getGroupHistoryLegacy", "group", "/api/group/history", map[string]any{
		"grid": groupStripG(p.GroupID), "count": groupIntOr(p.Count, 20),
	})
	if err != nil {
		return nil, err
	}
	data = groupUnwrapString(data)
	if t := bytes.TrimSpace(data); len(t) > 0 && t[0] == '"' {
		data = Raw(`{}`) // a string that is not JSON: JS falls back to {}
	}
	if list, ok := groupArray(data); ok {
		return groupWithMessages(nil, groupWrapMessages(a.sess.UID, list), nil)
	}
	if obj := groupObject(data); obj != nil {
		list, ok := groupArray(obj["groupMsgs"])
		if !ok {
			list, ok = groupArray(obj["msgs"])
		}
		if ok {
			return groupWithMessages(obj, groupWrapMessages(a.sess.UID, list), nil)
		}
		return data, nil
	}
	return Raw(`{"groupMsgs":[]}`), nil
}

type GetGroupInfoParams struct {
	GroupID groupIDList `json:"groupId"` // one ID or a list
}

// GetGroupInfo ports zca-js group.getGroupInfo.
// POST {group}/api/group/getmg-v2
//
// Version 0 is sent for every ID to force full data. Note (verified in
// production): memberIds is truncated for large groups on this endpoint; use
// GetGroupInfoV2 / GetGroupMembersFull for the roster.
func (a *API) GetGroupInfo(ctx context.Context, p GetGroupInfoParams) (Raw, error) {
	verMap := make(map[string]int, len(p.GroupID))
	for _, id := range p.GroupID {
		verMap[id] = 0
	}
	return a.post(ctx, "getGroupInfo", "group", "/api/group/getmg-v2", map[string]any{"gridVerMap": jsonString(verMap)})
}

type GetGroupInfoV2Params struct {
	GroupID string `json:"groupId"`
	// softty options. Passing any of them selects the softty GET variant.
	Mpage            *int `json:"mpage"`            // default 1
	Mcount           *int `json:"mcount"`           // default 100
	AvatarSize       *int `json:"avatarSize"`       // default 120
	MemberAvatarSize *int `json:"memberAvatarSize"` // default 120
	UseV1Endpoint    bool `json:"useV1Endpoint"`    // GET /api/group/getgi
}

// GetGroupInfoV2 ports zca-js group.getGroupInfoV2.
// POST {group}/api/group/getgi/v2 (default, fork) — Zalo PC cmd 11162
// GET {group}/api/group/getgi/v2 or GET {group}/api/group/getgi (softty, with options)
//
// The two JS sources differ. By DEFAULT this follows the fork, which is
// verified in production: POST with payload {grid} returns the complete
// memberIds in one call (checked on groups of 505 and 982 members). softty
// instead sends GET with paging ({grid, avatar_size, member_avatar_size,
// mpage, mcount, imei}); that variant is used only when the caller passes one
// of softty's options (mpage, mcount, avatarSize, memberAvatarSize or
// useV1Endpoint).
func (a *API) GetGroupInfoV2(ctx context.Context, p GetGroupInfoV2Params) (Raw, error) {
	if p.GroupID == "" {
		return nil, fmt.Errorf("zalo_personal: getGroupInfoV2: missing groupId")
	}
	softty := p.Mpage != nil || p.Mcount != nil || p.AvatarSize != nil || p.MemberAvatarSize != nil || p.UseV1Endpoint
	if !softty {
		return a.post(ctx, "getGroupInfoV2", "group", "/api/group/getgi/v2", map[string]any{"grid": p.GroupID})
	}
	payload := map[string]any{
		"grid":               groupStripG(p.GroupID),
		"avatar_size":        groupIntOr(p.AvatarSize, 120),
		"member_avatar_size": groupIntOr(p.MemberAvatarSize, 120),
	}
	if p.UseV1Endpoint {
		return a.get(ctx, "getGroupInfoV2", "group", "/api/group/getgi", payload)
	}
	payload["mpage"] = groupIntOr(p.Mpage, 1)
	payload["mcount"] = groupIntOr(p.Mcount, 100)
	payload["imei"] = a.sess.IMEI
	return a.get(ctx, "getGroupInfoV2", "group", "/api/group/getgi/v2", payload)
}

type GetGroupInviteBoxInfoParams struct {
	GroupID string `json:"groupId"`
	Mcount  *int   `json:"mcount"` // default 10
	Mpage   *int   `json:"mpage"`  // default 1
}

// GetGroupInviteBoxInfo ports zca-js group.getGroupInviteBoxInfo.
// GET {group}/api/group/inv-box/inv-info
//
// As in JS, groupInfo.topic.params (and its `extra`) are parsed when Zalo
// returns them as JSON strings; if the response has no such field it is
// returned unchanged.
func (a *API) GetGroupInviteBoxInfo(ctx context.Context, p GetGroupInviteBoxInfoParams) (Raw, error) {
	data, err := a.get(ctx, "getGroupInviteBoxInfo", "group", "/api/group/inv-box/inv-info", map[string]any{
		"grId": p.GroupID, "mcount": groupIntOr(p.Mcount, 10), "mpage": groupIntOr(p.Mpage, 1),
	})
	if err != nil {
		return nil, err
	}
	var root map[string]any
	if groupDecode(data, &root) != nil {
		return data, nil
	}
	info, _ := root["groupInfo"].(map[string]any)
	topic, _ := info["topic"].(map[string]any)
	s, ok := topic["params"].(string)
	if !ok {
		return data, nil
	}
	var params map[string]any
	if groupDecode([]byte(s), &params) != nil || params == nil {
		return data, nil
	}
	if es, ok := params["extra"].(string); ok {
		var extra any
		if groupDecode([]byte(es), &extra) == nil {
			params["extra"] = extra
		}
	}
	topic["params"] = params
	out, err := json.Marshal(root)
	if err != nil {
		return data, nil
	}
	return out, nil
}

type GetGroupInviteBoxListParams struct {
	Mpage      *int `json:"mpage"`      // default 1
	Page       *int `json:"page"`       // default 0
	InvPerPage *int `json:"invPerPage"` // default 12
	Mcount     *int `json:"mcount"`     // default 10
}

// GetGroupInviteBoxList ports zca-js group.getGroupInviteBoxList.
// GET {group}/api/group/inv-box/list
func (a *API) GetGroupInviteBoxList(ctx context.Context, p GetGroupInviteBoxListParams) (Raw, error) {
	return a.get(ctx, "getGroupInviteBoxList", "group", "/api/group/inv-box/list", map[string]any{
		"mpage":              groupIntOr(p.Mpage, 1),
		"page":               groupIntOr(p.Page, 0),
		"invPerPage":         groupIntOr(p.InvPerPage, 12),
		"mcount":             groupIntOr(p.Mcount, 10),
		"lastGroupId":        groupJSONNull,
		"avatar_size":        120,
		"member_avatar_size": 120,
	})
}

type GetGroupLinkDetailParams = GroupIDParams

// GetGroupLinkDetail ports zca-js group.getGroupLinkDetail.
// GET {group}/api/group/link/detail
func (a *API) GetGroupLinkDetail(ctx context.Context, p GetGroupLinkDetailParams) (Raw, error) {
	return a.get(ctx, "getGroupLinkDetail", "group", "/api/group/link/detail", map[string]any{"grid": p.GroupID, "imei": a.sess.IMEI})
}

type GetGroupLinkInfoParams struct {
	Link       string `json:"link"`
	MemberPage *int   `json:"memberPage"` // default 1
}

// GetGroupLinkInfo ports zca-js group.getGroupLinkInfo.
// GET {group}/api/group/link/ginfo
func (a *API) GetGroupLinkInfo(ctx context.Context, p GetGroupLinkInfoParams) (Raw, error) {
	return a.get(ctx, "getGroupLinkInfo", "group", "/api/group/link/ginfo", map[string]any{
		"link": p.Link, "avatar_size": 120, "member_avatar_size": 120, "mpage": groupIntOr(p.MemberPage, 1),
	})
}

type GetGroupListV3Params struct {
	Page  *int `json:"page"`  // default 1
	Count *int `json:"count"` // default 100
}

// GetGroupListV3 ports zca-js group.getGroupListV3.
// GET {group}/api/group/getlg/v3 (Zalo PC cmd 11161)
func (a *API) GetGroupListV3(ctx context.Context, p GetGroupListV3Params) (Raw, error) {
	return a.get(ctx, "getGroupListV3", "group", "/api/group/getlg/v3", map[string]any{
		"page": groupIntOr(p.Page, 1), "count": groupIntOr(p.Count, 100),
		"avatar_size": 120, "member_avatar_size": 120, "imei": a.sess.IMEI,
	})
}

type GetGroupMembersInfoParams struct {
	MemberID groupIDList `json:"memberId"` // one ID or a list
}

// GetGroupMembersInfo ports zca-js group.getGroupMembersInfo.
// GET {profile}/api/social/group/members
//
// Returns the raw response ({profiles, ...}); the package function
// FetchMemberProfiles is the typed, normalised counterpart. Note (verified in
// production): the globalId in these profiles is the VIEWER's, not the
// member's.
func (a *API) GetGroupMembersInfo(ctx context.Context, p GetGroupMembersInfoParams) (Raw, error) {
	versioned := make([]string, 0, len(p.MemberID))
	for _, id := range p.MemberID {
		if !strings.HasSuffix(id, "_0") {
			id += "_0"
		}
		versioned = append(versioned, id)
	}
	return a.get(ctx, "getGroupMembersInfo", "profile", "/api/social/group/members", map[string]any{"friend_pversion_map": versioned})
}

// GroupMessageStatusItem is one {tId, ids} query of getGroupMessageStatus.
type GroupMessageStatusItem struct {
	TID string      `json:"tId"`
	IDs groupIDList `json:"ids"`
}

type GetGroupMessageStatusParams struct {
	GroupID   string      `json:"groupId"`
	MemberIDs groupIDList `json:"memberIds"`
	// Items is the alternative multi-group form; when set, GroupID and
	// MemberIDs are ignored.
	Items []GroupMessageStatusItem `json:"items"`
}

// GetGroupMessageStatus ports zca-js group.getGroupMessageStatus.
// POST {group}/api/group/getStatusMsg (Zalo PC cmd 12017)
//
// The JS response normalisation is kept: the result is always an object
// carrying statusInfos.
func (a *API) GetGroupMessageStatus(ctx context.Context, p GetGroupMessageStatusParams) (Raw, error) {
	type item struct {
		TID string   `json:"tId"`
		IDs []string `json:"ids"`
	}
	var query []item
	if len(p.Items) > 0 {
		for _, it := range p.Items {
			query = append(query, item{TID: groupStripG(it.TID), IDs: it.IDs.strs()})
		}
	} else {
		if p.GroupID == "" {
			return nil, fmt.Errorf("zalo_personal: getGroupMessageStatus: missing groupId")
		}
		query = []item{{TID: groupStripG(p.GroupID), IDs: p.MemberIDs.strs()}}
	}
	data, err := a.post(ctx, "getGroupMessageStatus", "group", "/api/group/getStatusMsg", map[string]any{
		"param": jsonString(map[string]any{"data": query}),
	})
	if err != nil {
		return nil, err
	}
	if t := bytes.TrimSpace(data); len(t) > 0 && t[0] == '"' {
		if un := groupUnwrapString(data); !bytes.Equal(un, data) {
			data = un
			if obj := groupObject(data); obj != nil && groupTruthy(obj["data"]) {
				data = obj["data"]
			}
		}
	}
	if obj := groupObject(data); obj != nil {
		if _, ok := groupArray(obj["statusInfos"]); ok {
			return data, nil
		}
		if inner := groupObject(obj["data"]); inner != nil {
			if _, ok := groupArray(inner["statusInfos"]); ok {
				return obj["data"], nil
			}
		}
	}
	if list, ok := groupArray(data); ok {
		return json.Marshal(map[string]any{"statusInfos": list})
	}
	return Raw(`{"statusInfos":[]}`), nil
}

type GetMultiGroupCloudMessagesParams struct {
	GroupIDs []string `json:"groupIds"`
	Nretry   int      `json:"nretry"` // default 0
}

// GetMultiGroupCloudMessages ports zca-js group.getMultiGroupCloudMessages.
// GET {group_cloud_message}/api/cm/mget, query nretry (Zalo PC cmd 12503)
func (a *API) GetMultiGroupCloudMessages(ctx context.Context, p GetMultiGroupCloudMessagesParams) (Raw, error) {
	if len(p.GroupIDs) == 0 {
		return nil, fmt.Errorf("zalo_personal: getMultiGroupCloudMessages: missing groupIds")
	}
	return a.do(ctx, req{
		Op: "getMultiGroupCloudMessages", Service: "group_cloud_message", Path: "/api/cm/mget", Method: http.MethodGet,
		Payload: map[string]any{"groupIds": groupStripGAll(p.GroupIDs)},
		Query:   map[string]any{"nretry": p.Nretry},
	})
}

type GetPendingGroupMembersParams = GroupIDParams

// GetPendingGroupMembers ports zca-js group.getPendingGroupMembers.
// GET {group}/api/group/pending-mems/list
func (a *API) GetPendingGroupMembers(ctx context.Context, p GetPendingGroupMembersParams) (Raw, error) {
	return a.get(ctx, "getPendingGroupMembers", "group", "/api/group/pending-mems/list", map[string]any{"grid": p.GroupID, "imei": a.sess.IMEI})
}

type GetQuotaCommunityParams struct {
	GroupID  string `json:"groupId"`  // optional
	Language string `json:"language"` // default "vi"
}

// GetQuotaCommunity ports zca-js group.getQuotaCommunity.
// GET {group}/api/group/quota/community (Zalo PC cmd 12181)
func (a *API) GetQuotaCommunity(ctx context.Context, p GetQuotaCommunityParams) (Raw, error) {
	lang := p.Language
	if lang == "" {
		lang = "vi"
	}
	var grID any = groupJSONNull // JS sends grId: null when no group is given
	if p.GroupID != "" {
		grID = groupStripG(p.GroupID)
	}
	return a.get(ctx, "getQuotaCommunity", "group", "/api/group/quota/community", map[string]any{"language": lang, "grId": grID})
}

type GetRelatedFriendGroupParams struct {
	FriendID groupIDList `json:"friendId"` // one ID or a list
}

// GetRelatedFriendGroup ports zca-js group.getRelatedFriendGroup.
// POST {friend}/api/friend/group/related
func (a *API) GetRelatedFriendGroup(ctx context.Context, p GetRelatedFriendGroupParams) (Raw, error) {
	return a.post(ctx, "getRelatedFriendGroup", "friend", "/api/friend/group/related", map[string]any{
		"friend_ids": jsonString(p.FriendID.strs()), "imei": a.sess.IMEI,
	})
}

type InviteUserToGroupsParams struct {
	UserID  string      `json:"userId"`
	GroupID groupIDList `json:"groupId"` // one ID or a list
}

// InviteUserToGroups ports zca-js group.inviteUserToGroups.
// GET {group}/api/group/invite/multi
func (a *API) InviteUserToGroups(ctx context.Context, p InviteUserToGroupsParams) (Raw, error) {
	return a.get(ctx, "inviteUserToGroups", "group", "/api/group/invite/multi", map[string]any{
		"grids": p.GroupID.strs(), "member": p.UserID, "memberType": -1, "srcInteraction": 2, "clientLang": a.sess.Language,
	})
}

type JoinGroupInviteBoxParams = GroupIDParams

// JoinGroupInviteBox ports zca-js group.joinGroupInviteBox.
// GET {group}/api/group/inv-box/join
func (a *API) JoinGroupInviteBox(ctx context.Context, p JoinGroupInviteBoxParams) (Raw, error) {
	return a.get(ctx, "joinGroupInviteBox", "group", "/api/group/inv-box/join", map[string]any{"grid": p.GroupID, "lang": a.sess.Language})
}

type JoinGroupLinkParams struct {
	Link string `json:"link"`
	// ThrowOnPending returns Zalo's error for codes 240 / 178 (the zca-js
	// behaviour) instead of mapping them to a status.
	ThrowOnPending bool `json:"throwOnPending"`
}

// JoinGroupLink ports zca-js group.joinGroupLink.
// GET {group}/api/group/link/join
//
// Unlike JS, which throws on every non-zero code, the result is a status
// object, because two of Zalo's "errors" are normal outcomes in practice:
//
//	{"status":"joined"}            success (plus "data" when Zalo returns any)
//	{"status":"pending_approval"}  error 240: the group requires admin approval;
//	                               the join request WAS submitted
//	{"status":"already_member"}    error 178
//
// Set throwOnPending to get the *APIError for 240 / 178 instead.
func (a *API) JoinGroupLink(ctx context.Context, p JoinGroupLinkParams) (Raw, error) {
	data, err := a.get(ctx, "joinGroupLink", "group", "/api/group/link/join", map[string]any{
		"link": p.Link, "clientLang": a.sess.Language,
	})
	if err != nil {
		var ae *APIError
		if !p.ThrowOnPending && errors.As(err, &ae) {
			switch ae.Code {
			case ErrCodeWaitingApproval:
				return Raw(`{"status":"pending_approval"}`), nil
			case 178:
				return Raw(`{"status":"already_member"}`), nil
			}
		}
		return nil, err
	}
	out := map[string]any{"status": "joined"}
	if groupRawSet(data) && string(bytes.TrimSpace(data)) != `""` {
		out["data"] = data
	}
	return json.Marshal(out)
}

type LeaveGroupParams struct {
	GroupID string `json:"groupId"`
	Silent  bool   `json:"silent"`
}

// LeaveGroup ports zca-js group.leaveGroup.
// POST {group}/api/group/leave
func (a *API) LeaveGroup(ctx context.Context, p LeaveGroupParams) (Raw, error) {
	return a.post(ctx, "leaveGroup", "group", "/api/group/leave", map[string]any{
		"grids": []string{p.GroupID}, "imei": a.sess.IMEI, "silent": groupBoolInt(p.Silent), "language": a.sess.Language,
	})
}

type RemoveGroupBlockedMemberParams = GroupMembersParams

// RemoveGroupBlockedMember ports zca-js group.removeGroupBlockedMember.
// GET {group}/api/group/blockedmems/remove
func (a *API) RemoveGroupBlockedMember(ctx context.Context, p RemoveGroupBlockedMemberParams) (Raw, error) {
	return a.groupMembersCall(ctx, "removeGroupBlockedMember", http.MethodGet, "/api/group/blockedmems/remove", p.MemberID, p.GroupID, false)
}

type RemoveGroupDeputyParams = GroupMembersParams

// RemoveGroupDeputy ports zca-js group.removeGroupDeputy.
// GET {group}/api/group/admins/remove
func (a *API) RemoveGroupDeputy(ctx context.Context, p RemoveGroupDeputyParams) (Raw, error) {
	return a.groupMembersCall(ctx, "removeGroupDeputy", http.MethodGet, "/api/group/admins/remove", p.MemberID, p.GroupID, true)
}

type RemoveGroupTopicParams = GroupIDParams

// RemoveGroupTopic ports zca-js group.removeGroupTopic.
// POST {group}/api/group/topic/remove (Zalo PC cmd 11829)
func (a *API) RemoveGroupTopic(ctx context.Context, p RemoveGroupTopicParams) (Raw, error) {
	return a.post(ctx, "removeGroupTopic", "group", "/api/group/topic/remove", map[string]any{"grid": groupStripG(p.GroupID)})
}

type RemoveUserFromGroupParams = GroupMembersParams

// RemoveUserFromGroup ports zca-js group.removeUserFromGroup.
// POST {group}/api/group/kickout
func (a *API) RemoveUserFromGroup(ctx context.Context, p RemoveUserFromGroupParams) (Raw, error) {
	return a.groupMembersCall(ctx, "removeUserFromGroup", http.MethodPost, "/api/group/kickout", p.MemberID, p.GroupID, true)
}

type RemoveUserFromGroupsParams struct {
	GroupIDs       groupIDList `json:"groupIds"` // one ID or a list
	MemberID       string      `json:"memberId"`
	SrcInteraction *int        `json:"srcInteraction"` // default 2
}

// RemoveUserFromGroups ports zca-js group.removeUserFromGroups.
// GET {group}/api/group/kickout/multi (Zalo PC cmd 12606)
func (a *API) RemoveUserFromGroups(ctx context.Context, p RemoveUserFromGroupsParams) (Raw, error) {
	return a.get(ctx, "removeUserFromGroups", "group", "/api/group/kickout/multi", map[string]any{
		"grids": groupStripGAll(p.GroupIDs), "member": p.MemberID, "srcInteraction": groupIntOr(p.SrcInteraction, 2),
	})
}

type ReviewPendingMemberRequestParams struct {
	Members   groupIDList `json:"members"` // one ID or a list
	IsApprove bool        `json:"isApprove"`
	GroupID   string      `json:"groupId"`
}

// ReviewPendingMemberRequest ports zca-js group.reviewPendingMemberRequest.
// GET {group}/api/group/pending-mems/review
//
// The JS `payload` object ({members, isApprove}) is flattened into the
// params. The response maps each member ID to a status code: 0 success,
// 170 not in the pending list, 178 already in the group, 166 no permission.
func (a *API) ReviewPendingMemberRequest(ctx context.Context, p ReviewPendingMemberRequestParams) (Raw, error) {
	return a.get(ctx, "reviewPendingMemberRequest", "group", "/api/group/pending-mems/review", map[string]any{
		"grid": p.GroupID, "members": p.Members.strs(), "isApprove": groupBoolInt(p.IsApprove),
	})
}

type UpdateGroupSettingsParams struct {
	BlockName        bool   `json:"blockName"`
	SignAdminMsg     bool   `json:"signAdminMsg"`
	SetTopicOnly     bool   `json:"setTopicOnly"`
	EnableMsgHistory bool   `json:"enableMsgHistory"`
	JoinAppr         bool   `json:"joinAppr"`
	LockCreatePost   bool   `json:"lockCreatePost"`
	LockCreatePoll   bool   `json:"lockCreatePoll"`
	LockSendMsg      bool   `json:"lockSendMsg"`
	LockViewMember   bool   `json:"lockViewMember"`
	GroupID          string `json:"groupId"`
}

// UpdateGroupSettings ports zca-js group.updateGroupSettings.
// GET {group}/api/group/setting/update
//
// The JS `options` object is flattened into the params. As in JS, every
// setting is sent on each call: an option left out is turned OFF.
func (a *API) UpdateGroupSettings(ctx context.Context, p UpdateGroupSettingsParams) (Raw, error) {
	return a.get(ctx, "updateGroupSettings", "group", "/api/group/setting/update", map[string]any{
		"blockName":        groupBoolInt(p.BlockName),
		"signAdminMsg":     groupBoolInt(p.SignAdminMsg),
		"setTopicOnly":     groupBoolInt(p.SetTopicOnly),
		"enableMsgHistory": groupBoolInt(p.EnableMsgHistory),
		"joinAppr":         groupBoolInt(p.JoinAppr),
		"lockCreatePost":   groupBoolInt(p.LockCreatePost),
		"lockCreatePoll":   groupBoolInt(p.LockCreatePoll),
		"lockSendMsg":      groupBoolInt(p.LockSendMsg),
		"lockViewMember":   groupBoolInt(p.LockViewMember),
		"bannFeature":      0,
		"dirtyMedia":       0,
		"banDuration":      0,
		"blocked_members":  []string{},
		"grid":             p.GroupID,
		"imei":             a.sess.IMEI,
	})
}

type UpgradeGroupToCommunityParams = GroupIDParams

// UpgradeGroupToCommunity ports zca-js group.upgradeGroupToCommunity.
// GET {group}/api/group/upgrade/community
func (a *API) UpgradeGroupToCommunity(ctx context.Context, p UpgradeGroupToCommunityParams) (Raw, error) {
	return a.get(ctx, "upgradeGroupToCommunity", "group", "/api/group/upgrade/community", map[string]any{
		"grId": p.GroupID, "language": a.sess.Language,
	})
}

// --- fork / Ant CRM extras ---

type GetGroupMembersFullParams = GroupIDParams

// GetGroupMembersFull ports the fork's group.getGroupMembersFull (not in softty).
// POST {group}/api/group/getgi/v2, then GET {profile}/api/social/group/members in batches
//
// Wraps FetchGroupMembers: the full roster with names and admin/creator
// flags, as {groupId, name, totalMember, missingProfiles, members[]}.
func (a *API) GetGroupMembersFull(ctx context.Context, p GetGroupMembersFullParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	if p.GroupID == "" {
		return nil, fmt.Errorf("zalo_personal: getGroupMembersFull: missing groupId")
	}
	detail, err := FetchGroupMembers(ctx, a.sess, p.GroupID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(detail)
}

type GetGroupInfoLegacyParams struct {
	GroupID groupIDList `json:"groupId"` // one ID or a list
}

// GetGroupInfoLegacy is an Ant CRM extra (in neither zca-js source): the OLD
// group-info endpoint.
// POST {group}/api/group/getmg
//
// Payload {grids, avatar_size: 120, member_avatar_size: 120, imei} (imei is
// required). Returns {[groupId]: GroupInfo} with the complete memberIds.
// Verified in production: unlike getgi/v2 and getmg-v2 it can be read by an
// account that is a member, WAS a member, or has only SUBMITTED a join
// request (joinGroupLink answered 240) — immediately, without waiting for
// approval. An account that never interacted with the group gets error 164.
// hasMoreMember is unreliable noise on this endpoint.
func (a *API) GetGroupInfoLegacy(ctx context.Context, p GetGroupInfoLegacyParams) (Raw, error) {
	if len(p.GroupID) == 0 {
		return nil, fmt.Errorf("zalo_personal: getGroupInfoLegacy: missing groupId")
	}
	return a.post(ctx, "getGroupInfoLegacy", "group", "/api/group/getmg", map[string]any{
		"grids": p.GroupID.strs(), "avatar_size": 120, "member_avatar_size": 120, "imei": a.sess.IMEI,
	})
}
