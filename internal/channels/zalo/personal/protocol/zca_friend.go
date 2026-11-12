package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func init() {
	register("acceptFriendRequest", "friend", (*API).AcceptFriendRequest)
	register("blockUser", "friend", (*API).BlockUser)
	register("blockViewFeed", "friend", (*API).BlockViewFeed)
	register("changeFriendAlias", "friend", (*API).ChangeFriendAlias)
	register("clearUnreadFriendRequests", "friend", (*API).ClearUnreadFriendRequests)
	register("findUser", "friend", (*API).FindUser)
	register("findUserByUsername", "friend", (*API).FindUserByUsername)
	register("getAliasList", "friend", (*API).GetAliasList)
	register("getAliasListV2", "friend", (*API).GetAliasListV2)
	register("getAllFriends", "friend", (*API).GetAllFriends)
	register("getBlockFriends", "friend", (*API).GetBlockFriends)
	register("getCloseFriends", "friend", (*API).GetCloseFriends)
	register("getExtraFriendInfo", "friend", (*API).GetExtraFriendInfo)
	register("getFriendBoardList", "friend", (*API).GetFriendBoardList)
	register("getFriendOnlines", "friend", (*API).GetFriendOnlines)
	register("getFriendProfilesV2", "friend", (*API).GetFriendProfilesV2)
	register("getFriendRecommendations", "friend", (*API).GetFriendRecommendations)
	register("getFriendRequestStatus", "friend", (*API).GetFriendRequestStatus)
	register("getFriendsActivePCWeb", "friend", (*API).GetFriendsActivePCWeb)
	register("getFriendsEmojiStatus", "friend", (*API).GetFriendsEmojiStatus)
	register("getLastReadContactTab", "friend", (*API).GetLastReadContactTab)
	register("getMultiUserQRCodes", "friend", (*API).GetMultiUserQRCodes)
	register("getMultiUsersByPhones", "friend", (*API).GetMultiUsersByPhones)
	register("getPhonebookV2", "friend", (*API).GetPhonebookV2)
	register("getSentFriendRequest", "friend", (*API).GetSentFriendRequest)
	register("lastOnline", "friend", (*API).LastOnline)
	register("readContactTab", "friend", (*API).ReadContactTab)
	register("rejectFriendRequest", "friend", (*API).RejectFriendRequest)
	register("removeFriend", "friend", (*API).RemoveFriend)
	register("removeFriendAlias", "friend", (*API).RemoveFriendAlias)
	register("removeFriendRecommendation", "friend", (*API).RemoveFriendRecommendation)
	register("removeFriendRecommendationV2", "friend", (*API).RemoveFriendRecommendationV2)
	register("sendFriendRequest", "friend", (*API).SendFriendRequest)
	register("unblockUser", "friend", (*API).UnblockUser)
	register("undoFriendRequest", "friend", (*API).UndoFriendRequest)
	register("updateCloseFriend", "friend", (*API).UpdateCloseFriend)
	register("verifyFriend", "friend", (*API).VerifyFriend)
}

// zca-js AvatarSize enum values used as defaults in this domain.
const (
	friendAvatarSmall = 120 // AvatarSize.Small
	friendAvatarLarge = 240 // AvatarSize.Large
)

// friendEmojiStatusFallback is zca-js ZALO_DOMAINS.EMOJI_STATUS_FALLBACK,
// used when the service map has no emoji_stt entry.
const friendEmojiStatusFallback = "https://emoji-status.chat.zalo.me"

// friendStrings is a list of strings that also accepts a single JSON string,
// mirroring zca-js arguments typed `string | string[]`.
type friendStrings []string

func (s *friendStrings) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*s = nil
		return nil
	}
	if b[0] == '[' {
		var list []string
		if err := json.Unmarshal(b, &list); err != nil {
			return err
		}
		*s = list
		return nil
	}
	var one string
	if err := json.Unmarshal(b, &one); err != nil {
		return err
	}
	*s = friendStrings{one}
	return nil
}

// friendScalar is a string that also accepts a JSON number (kept verbatim),
// for JS arguments that are passed through String(...).
type friendScalar string

func (s *friendScalar) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*s = ""
		return nil
	}
	if b[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*s = friendScalar(v)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*s = friendScalar(n.String())
	return nil
}

// friendIntOr returns v, or def when v is zero (JS default-argument behaviour
// for values where 0 is not meaningful).
func friendIntOr(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

// friendNormPhone ports the zca-js phone normalisation: a leading "0" becomes
// "84" only when the session language is "vi".
func friendNormPhone(phone, language string) string {
	if strings.HasPrefix(phone, "0") && language == "vi" {
		return "84" + phone[1:]
	}
	return phone
}

// friendPversionMap ports `id.includes("_") ? id : id + "_0"`.
func friendPversionMap(ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		if strings.Contains(id, "_") {
			out[i] = id
		} else {
			out[i] = id + "_0"
		}
	}
	return out
}

type AcceptFriendRequestParams struct {
	FriendID string `json:"friendId"`
}

// AcceptFriendRequest ports zca-js friend.acceptFriendRequest.
// POST {friend}/api/friend/accept
func (a *API) AcceptFriendRequest(ctx context.Context, p AcceptFriendRequestParams) (Raw, error) {
	return a.post(ctx, "acceptFriendRequest", "friend", "/api/friend/accept", map[string]any{
		"fid":      p.FriendID,
		"language": a.sess.Language,
	})
}

type BlockUserParams struct {
	UserID string `json:"userId"`
}

// BlockUser ports zca-js friend.blockUser.
// POST {friend}/api/friend/block
func (a *API) BlockUser(ctx context.Context, p BlockUserParams) (Raw, error) {
	return a.post(ctx, "blockUser", "friend", "/api/friend/block", map[string]any{
		"fid":  p.UserID,
		"imei": a.sess.IMEI,
	})
}

type BlockViewFeedParams struct {
	IsBlockFeed bool   `json:"isBlockFeed"`
	UserID      string `json:"userId"`
}

// BlockViewFeed ports zca-js friend.blockViewFeed.
// POST {friend}/api/friend/feed/block
func (a *API) BlockViewFeed(ctx context.Context, p BlockViewFeedParams) (Raw, error) {
	block := 0
	if p.IsBlockFeed {
		block = 1
	}
	return a.post(ctx, "blockViewFeed", "friend", "/api/friend/feed/block", map[string]any{
		"fid":         p.UserID,
		"isBlockFeed": block,
		"imei":        a.sess.IMEI,
	})
}

type ChangeFriendAliasParams struct {
	Alias    string `json:"alias"`
	FriendID string `json:"friendId"`
}

// ChangeFriendAlias ports zca-js friend.changeFriendAlias.
// GET {alias}/api/alias/update
func (a *API) ChangeFriendAlias(ctx context.Context, p ChangeFriendAliasParams) (Raw, error) {
	return a.get(ctx, "changeFriendAlias", "alias", "/api/alias/update", map[string]any{
		"friendId": p.FriendID,
		"alias":    p.Alias,
		"imei":     a.sess.IMEI,
	})
}

type ClearUnreadFriendRequestsParams struct {
	UidsSeen friendStrings `json:"uidsSeen"`
}

// ClearUnreadFriendRequests ports zca-js friend.clearUnreadFriendRequests.
// POST {friend}/api/friend/recommendsv2/read-requests (Zalo PC cmd 12232)
// Like the JS, an empty list makes no request and returns `{}`.
func (a *API) ClearUnreadFriendRequests(ctx context.Context, p ClearUnreadFriendRequestsParams) (Raw, error) {
	if len(p.UidsSeen) == 0 {
		return Raw("{}"), nil
	}
	return a.post(ctx, "clearUnreadFriendRequests", "friend", "/api/friend/recommendsv2/read-requests", map[string]any{
		"uids_seen": []string(p.UidsSeen),
	})
}

type FindUserParams struct {
	PhoneNumber string `json:"phoneNumber"`
	AvatarSize  int    `json:"avatarSize"` // default 240 (AvatarSize.Large)
}

// FindUser ports zca-js friend.findUser (lookup by phone number).
// GET {friend}/api/friend/profile/get
// A leading "0" is rewritten to "84" only when the session language is "vi".
// The JS callback that tolerates error code 216 is dead code (utils.resolve
// throws on any error before invoking it), so 216 is returned as an error.
func (a *API) FindUser(ctx context.Context, p FindUserParams) (Raw, error) {
	if p.PhoneNumber == "" {
		return nil, fmt.Errorf("zalo_personal: findUser: missing phoneNumber")
	}
	return a.get(ctx, "findUser", "friend", "/api/friend/profile/get", map[string]any{
		"phone":       friendNormPhone(p.PhoneNumber, a.sess.Language),
		"avatar_size": friendIntOr(p.AvatarSize, friendAvatarLarge),
		"language":    a.sess.Language,
		"imei":        a.sess.IMEI,
		"reqSrc":      40,
	})
}

type FindUserByUsernameParams struct {
	Username   string `json:"username"`
	AvatarSize int    `json:"avatarSize"` // default 240 (AvatarSize.Large)
}

// FindUserByUsername ports zca-js friend.findUserByUsername.
// GET {friend}/api/friend/search/by-user-name
func (a *API) FindUserByUsername(ctx context.Context, p FindUserByUsernameParams) (Raw, error) {
	return a.get(ctx, "findUserByUsername", "friend", "/api/friend/search/by-user-name", map[string]any{
		"user_name":   p.Username,
		"avatar_size": friendIntOr(p.AvatarSize, friendAvatarLarge),
	})
}

type GetAliasListParams struct {
	Count int `json:"count"` // default 100
	Page  int `json:"page"`  // default 1
}

// GetAliasList ports zca-js friend.getAliasList.
// GET {alias}/api/alias/list
func (a *API) GetAliasList(ctx context.Context, p GetAliasListParams) (Raw, error) {
	return a.get(ctx, "getAliasList", "alias", "/api/alias/list", map[string]any{
		"page":  friendIntOr(p.Page, 1),
		"count": friendIntOr(p.Count, 100),
		"imei":  a.sess.IMEI,
	})
}

type GetAliasListV2Params struct {
	Page  int `json:"page"`  // default 1
	Count int `json:"count"` // default 100
}

// GetAliasListV2 ports zca-js friend.getAliasListV2.
// GET {alias}/api/alias/list/v2 (Zalo PC cmd 12205)
func (a *API) GetAliasListV2(ctx context.Context, p GetAliasListV2Params) (Raw, error) {
	return a.get(ctx, "getAliasListV2", "alias", "/api/alias/list/v2", map[string]any{
		"page":  friendIntOr(p.Page, 1),
		"count": friendIntOr(p.Count, 100),
		"src":   -1,
		"imei":  a.sess.IMEI,
	})
}

type GetAllFriendsParams struct {
	Count      int `json:"count"`      // default 20000
	Page       int `json:"page"`       // default 1
	AvatarSize int `json:"avatarSize"` // default 120 (AvatarSize.Small)
}

// GetAllFriends ports zca-js friend.getAllFriends.
// GET {profile}/api/social/friend/getfriends
// Unlike FetchFriends (which keeps four fields for the picker UI) this returns
// the full raw friend list.
func (a *API) GetAllFriends(ctx context.Context, p GetAllFriendsParams) (Raw, error) {
	return a.do(ctx, req{
		Op: "getAllFriends", Service: "profile", Path: "/api/social/friend/getfriends", Method: http.MethodGet,
		Payload: map[string]any{
			"incInvalid":  1,
			"page":        friendIntOr(p.Page, 1),
			"count":       friendIntOr(p.Count, 20000),
			"avatar_size": friendIntOr(p.AvatarSize, friendAvatarSmall),
			"actiontime":  0,
			"imei":        a.sess.IMEI,
		},
	})
}

type GetBlockFriendsParams struct {
	Page       int `json:"page"`       // default 1
	Count      int `json:"count"`      // default 50
	AvatarSize int `json:"avatarSize"` // default 120
}

// GetBlockFriends ports zca-js friend.getBlockFriends.
// GET {friend}/api/friend/blocklistv2 (Zalo PC cmd 11429)
func (a *API) GetBlockFriends(ctx context.Context, p GetBlockFriendsParams) (Raw, error) {
	return a.get(ctx, "getBlockFriends", "friend", "/api/friend/blocklistv2", map[string]any{
		"page":   friendIntOr(p.Page, 1),
		"count":  friendIntOr(p.Count, 50),
		"avatar": friendIntOr(p.AvatarSize, 120),
	})
}

type GetCloseFriendsParams struct{}

// GetCloseFriends ports zca-js friend.getCloseFriends.
// GET {profile}/api/social/friend/getclosedfriends
func (a *API) GetCloseFriends(ctx context.Context, _ GetCloseFriendsParams) (Raw, error) {
	return a.get(ctx, "getCloseFriends", "profile", "/api/social/friend/getclosedfriends", map[string]any{})
}

type GetExtraFriendInfoParams struct {
	FriendIDs []string `json:"friendIds"`
}

// GetExtraFriendInfo ports zca-js friend.getExtraFriendInfo.
// POST {friend}/api/friend/context/multiget (Zalo PC cmd 11442)
// Like the JS, an empty list makes no request and returns `{}`.
func (a *API) GetExtraFriendInfo(ctx context.Context, p GetExtraFriendInfoParams) (Raw, error) {
	if len(p.FriendIDs) == 0 {
		return Raw("{}"), nil
	}
	return a.post(ctx, "getExtraFriendInfo", "friend", "/api/friend/context/multiget", map[string]any{
		"fids": p.FriendIDs,
		"imei": a.sess.IMEI,
	})
}

type GetFriendBoardListParams struct {
	ConversationID string `json:"conversationId"`
}

// GetFriendBoardList ports zca-js friend.getFriendBoardList.
// GET {friend_board}/api/friendboard/list
func (a *API) GetFriendBoardList(ctx context.Context, p GetFriendBoardListParams) (Raw, error) {
	return a.get(ctx, "getFriendBoardList", "friend_board", "/api/friendboard/list", map[string]any{
		"conversationId": p.ConversationID,
		"version":        0,
		"imei":           a.sess.IMEI,
	})
}

type GetFriendOnlinesParams struct{}

// GetFriendOnlines ports zca-js friend.getFriendOnlines.
// GET {profile}/api/social/friend/onlines
// The JS callback is replicated: each `onlines[].status` that is a JSON
// string like `{"status":"..."}` is replaced by its inner status string. If
// the response cannot be reshaped it is returned unchanged.
func (a *API) GetFriendOnlines(ctx context.Context, _ GetFriendOnlinesParams) (Raw, error) {
	raw, err := a.get(ctx, "getFriendOnlines", "profile", "/api/social/friend/onlines", map[string]any{
		"imei": a.sess.IMEI,
	})
	if err != nil {
		return nil, err
	}
	return friendFlattenOnlineStatus(raw), nil
}

func friendFlattenOnlineStatus(raw Raw) Raw {
	var data map[string]json.RawMessage
	if json.Unmarshal(raw, &data) != nil {
		return raw
	}
	var onlines []map[string]json.RawMessage
	if json.Unmarshal(data["onlines"], &onlines) != nil || onlines == nil {
		return raw
	}
	changed := false
	for _, o := range onlines {
		var status string
		if json.Unmarshal(o["status"], &status) != nil {
			continue
		}
		var parsed struct {
			Status *string `json:"status"`
		}
		if json.Unmarshal([]byte(status), &parsed) != nil || parsed.Status == nil {
			continue
		}
		b, err := json.Marshal(*parsed.Status)
		if err != nil {
			continue
		}
		o["status"] = b
		changed = true
	}
	if !changed {
		return raw
	}
	b, err := json.Marshal(onlines)
	if err != nil {
		return raw
	}
	data["onlines"] = b
	out, err := json.Marshal(data)
	if err != nil {
		return raw
	}
	return out
}

type GetFriendProfilesV2Params struct {
	FriendIDs        friendStrings `json:"friendIds"`
	PhonebookVersion int           `json:"phonebookVersion"` // default 0
	AvatarSize       int           `json:"avatarSize"`       // default 120
	Language         string        `json:"language"`         // default session language, then "vi"
	ShowOnlineStatus *bool         `json:"showOnlineStatus"` // default true
}

// GetFriendProfilesV2 ports zca-js friend.getFriendProfilesV2. The JS
// `options` object is flattened into the params struct.
// POST {profile}/api/social/friend/getprofiles/v2 (Zalo PC cmd 11140)
func (a *API) GetFriendProfilesV2(ctx context.Context, p GetFriendProfilesV2Params) (Raw, error) {
	if len(p.FriendIDs) == 0 {
		return nil, fmt.Errorf("zalo_personal: getFriendProfilesV2: missing friendIds")
	}
	show := 1
	if p.ShowOnlineStatus != nil && !*p.ShowOnlineStatus {
		show = 0
	}
	return a.post(ctx, "getFriendProfilesV2", "profile", "/api/social/friend/getprofiles/v2", map[string]any{
		"phonebook_version":   p.PhonebookVersion,
		"friend_pversion_map": friendPversionMap(p.FriendIDs),
		"avatar_size":         friendIntOr(p.AvatarSize, 120),
		"language":            a.friendLanguage(p.Language),
		"show_online_status":  show,
		"imei":                a.sess.IMEI,
	})
}

// friendLanguage ports `options.language ?? ctx.language ?? "vi"`.
func (a *API) friendLanguage(opt string) string {
	if opt != "" {
		return opt
	}
	if a.sess.Language != "" {
		return a.sess.Language
	}
	return "vi"
}

type GetFriendRecommendationsParams struct{}

// GetFriendRecommendations ports zca-js friend.getFriendRecommendations.
// GET {friend}/api/friend/recommendsv2/list
func (a *API) GetFriendRecommendations(ctx context.Context, _ GetFriendRecommendationsParams) (Raw, error) {
	return a.get(ctx, "getFriendRecommendations", "friend", "/api/friend/recommendsv2/list", map[string]any{
		"imei": a.sess.IMEI,
	})
}

type GetFriendRequestStatusParams struct {
	FriendID string `json:"friendId"`
}

// GetFriendRequestStatus ports zca-js friend.getFriendRequestStatus.
// GET {friend}/api/friend/reqstatus
func (a *API) GetFriendRequestStatus(ctx context.Context, p GetFriendRequestStatusParams) (Raw, error) {
	return a.get(ctx, "getFriendRequestStatus", "friend", "/api/friend/reqstatus", map[string]any{
		"fid":  p.FriendID,
		"imei": a.sess.IMEI,
	})
}

type GetFriendsActivePCWebParams struct{}

// GetFriendsActivePCWeb ports zca-js friend.getFriendsActivePCWeb.
// GET {profile}/api/social/friend/active-pcweb (Zalo PC cmd 12072), no params.
func (a *API) GetFriendsActivePCWeb(ctx context.Context, _ GetFriendsActivePCWebParams) (Raw, error) {
	return a.do(ctx, req{
		Op: "getFriendsActivePCWeb", Service: "profile", Path: "/api/social/friend/active-pcweb",
		Method: http.MethodGet, NoParams: true,
	})
}

type GetFriendsEmojiStatusParams struct {
	Version          int          `json:"version"`          // default 0
	FromUID          string       `json:"fromUid"`          // default "0"
	MaxEmojiStatusID friendScalar `json:"maxEmojiStatusId"` // default "0"; always sent as a string
	Page             int          `json:"page"`             // default 1
}

// GetFriendsEmojiStatus ports zca-js friend.getFriendsEmojiStatus. The JS
// `options` object is flattened into the params struct.
// GET {emoji_stt}/api/v1/emoji-status/friends (Zalo PC cmd 16301)
// Falls back to https://emoji-status.chat.zalo.me when the service map has no
// emoji_stt entry, as the JS does.
func (a *API) GetFriendsEmojiStatus(ctx context.Context, p GetFriendsEmojiStatusParams) (Raw, error) {
	from := p.FromUID
	if from == "" {
		from = "0"
	}
	maxID := string(p.MaxEmojiStatusID)
	if maxID == "" {
		maxID = "0"
	}
	r := req{
		Op: "getFriendsEmojiStatus", Service: "emoji_stt", Path: "/api/v1/emoji-status/friends", Method: http.MethodGet,
		Payload: map[string]any{
			"version":          p.Version,
			"fromUid":          from,
			"maxEmojiStatusId": maxID,
			"page":             friendIntOr(p.Page, 1),
		},
	}
	if a.sess != nil && getServiceURL(a.sess, "emoji_stt") == "" {
		r.BaseURL = friendEmojiStatusFallback
	}
	return a.do(ctx, r)
}

type GetLastReadContactTabParams struct{}

// GetLastReadContactTab ports zca-js friend.getLastReadContactTab.
// GET {friend}/api/friend/last-read-contact-tab (Zalo PC cmd 12230), no params.
func (a *API) GetLastReadContactTab(ctx context.Context, _ GetLastReadContactTabParams) (Raw, error) {
	return a.do(ctx, req{
		Op: "getLastReadContactTab", Service: "friend", Path: "/api/friend/last-read-contact-tab",
		Method: http.MethodGet, NoParams: true,
	})
}

type GetMultiUserQRCodesParams struct {
	Fids friendStrings `json:"fids"`
}

// GetMultiUserQRCodes ports zca-js friend.getMultiUserQRCodes.
// POST {friend}/api/friend/mget-qr (Zalo PC cmd 12128)
func (a *API) GetMultiUserQRCodes(ctx context.Context, p GetMultiUserQRCodesParams) (Raw, error) {
	return a.post(ctx, "getMultiUserQRCodes", "friend", "/api/friend/mget-qr", map[string]any{
		"fids": friendList(p.Fids),
	})
}

// friendList returns a non-nil slice so an empty list encodes as [] like JS.
func friendList(s friendStrings) []string {
	if s == nil {
		return []string{}
	}
	return []string(s)
}

type GetMultiUsersByPhonesParams struct {
	PhoneNumbers friendStrings `json:"phoneNumbers"`
	AvatarSize   int           `json:"avatarSize"` // default 240 (AvatarSize.Large)
}

// GetMultiUsersByPhones ports zca-js friend.getMultiUsersByPhones.
// GET {friend}/api/friend/profile/multiget
// Each phone gets the same normalisation as findUser (leading "0" -> "84"
// when the session language is "vi").
func (a *API) GetMultiUsersByPhones(ctx context.Context, p GetMultiUsersByPhonesParams) (Raw, error) {
	if p.PhoneNumbers == nil {
		return nil, fmt.Errorf("zalo_personal: getMultiUsersByPhones: missing phoneNumbers")
	}
	phones := make([]string, len(p.PhoneNumbers))
	for i, ph := range p.PhoneNumbers {
		phones[i] = friendNormPhone(ph, a.sess.Language)
	}
	return a.get(ctx, "getMultiUsersByPhones", "friend", "/api/friend/profile/multiget", map[string]any{
		"phones":      phones,
		"avatar_size": friendIntOr(p.AvatarSize, friendAvatarLarge),
		"language":    a.sess.Language,
	})
}

type GetPhonebookV2Params struct {
	PhonebookVersion int `json:"phonebookVersion"` // default 0 (full phonebook)
}

// GetPhonebookV2 ports zca-js friend.getPhonebookV2.
// GET {profile}/api/social/friend/phonebook/v2 (Zalo PC cmd 12428)
func (a *API) GetPhonebookV2(ctx context.Context, p GetPhonebookV2Params) (Raw, error) {
	return a.get(ctx, "getPhonebookV2", "profile", "/api/social/friend/phonebook/v2", map[string]any{
		"phonebook_version": p.PhonebookVersion,
	})
}

type GetSentFriendRequestParams struct{}

// GetSentFriendRequest ports zca-js friend.getSentFriendRequest.
// GET {friend}/api/friend/requested/list
// Zalo may answer error code 112 when there are no sent requests.
func (a *API) GetSentFriendRequest(ctx context.Context, _ GetSentFriendRequestParams) (Raw, error) {
	return a.get(ctx, "getSentFriendRequest", "friend", "/api/friend/requested/list", map[string]any{
		"imei": a.sess.IMEI,
	})
}

type LastOnlineParams struct {
	UID string `json:"uid"`
}

// LastOnline ports zca-js friend.lastOnline.
// GET {profile}/api/social/profile/lastOnline
func (a *API) LastOnline(ctx context.Context, p LastOnlineParams) (Raw, error) {
	return a.get(ctx, "lastOnline", "profile", "/api/social/profile/lastOnline", map[string]any{
		"uid":       p.UID,
		"conv_type": 1,
		"imei":      a.sess.IMEI,
	})
}

type ReadContactTabParams struct {
	Ts int64 `json:"ts"` // default now (ms)
}

// ReadContactTab ports zca-js friend.readContactTab.
// POST {friend}/api/friend/read-contact-tab (Zalo PC cmd 12231)
func (a *API) ReadContactTab(ctx context.Context, p ReadContactTabParams) (Raw, error) {
	ts := p.Ts
	if ts == 0 {
		ts = time.Now().UnixMilli()
	}
	return a.post(ctx, "readContactTab", "friend", "/api/friend/read-contact-tab", map[string]any{
		"ts": ts,
	})
}

type RejectFriendRequestParams struct {
	FriendID string `json:"friendId"`
}

// RejectFriendRequest ports zca-js friend.rejectFriendRequest.
// POST {friend}/api/friend/reject
func (a *API) RejectFriendRequest(ctx context.Context, p RejectFriendRequestParams) (Raw, error) {
	return a.post(ctx, "rejectFriendRequest", "friend", "/api/friend/reject", map[string]any{
		"fid": p.FriendID,
	})
}

type RemoveFriendParams struct {
	FriendID string `json:"friendId"`
}

// RemoveFriend ports zca-js friend.removeFriend.
// POST {friend}/api/friend/remove
func (a *API) RemoveFriend(ctx context.Context, p RemoveFriendParams) (Raw, error) {
	return a.post(ctx, "removeFriend", "friend", "/api/friend/remove", map[string]any{
		"fid":  p.FriendID,
		"imei": a.sess.IMEI,
	})
}

type RemoveFriendAliasParams struct {
	FriendID string `json:"friendId"`
}

// RemoveFriendAlias ports zca-js friend.removeFriendAlias.
// GET {alias}/api/alias/remove
func (a *API) RemoveFriendAlias(ctx context.Context, p RemoveFriendAliasParams) (Raw, error) {
	return a.get(ctx, "removeFriendAlias", "alias", "/api/alias/remove", map[string]any{
		"friendId": p.FriendID,
	})
}

type RemoveFriendRecommendationParams struct {
	UID string `json:"uid"`
	Src int    `json:"src"` // default 0
}

// RemoveFriendRecommendation ports zca-js friend.removeFriendRecommendation.
// POST {friend}/api/friend/recommends/remove (Zalo PC cmd 11432)
func (a *API) RemoveFriendRecommendation(ctx context.Context, p RemoveFriendRecommendationParams) (Raw, error) {
	return a.post(ctx, "removeFriendRecommendation", "friend", "/api/friend/recommends/remove", map[string]any{
		"uid": p.UID,
		"src": p.Src,
	})
}

type RemoveFriendRecommendationV2Params struct {
	UID  string `json:"uid"`
	Src  int    `json:"src"`  // default 0
	Type int    `json:"type"` // default 0 (recommendation type, not a thread type)
}

// RemoveFriendRecommendationV2 ports zca-js friend.removeFriendRecommendationV2.
// POST {friend}/api/friend/recommendsv2/remove (Zalo PC cmd 11438)
func (a *API) RemoveFriendRecommendationV2(ctx context.Context, p RemoveFriendRecommendationV2Params) (Raw, error) {
	return a.post(ctx, "removeFriendRecommendationV2", "friend", "/api/friend/recommendsv2/remove", map[string]any{
		"uid":  p.UID,
		"src":  p.Src,
		"type": p.Type,
	})
}

type SendFriendRequestParams struct {
	Msg    string `json:"msg"`
	UserID string `json:"userId"`
}

// SendFriendRequest ports zca-js friend.sendFriendRequest.
// POST {friend}/api/friend/sendreq
// Zalo may answer 225 (already friends), 215 (blocked) or 222 (the user
// already sent you a request; yours is treated as an acceptance).
func (a *API) SendFriendRequest(ctx context.Context, p SendFriendRequestParams) (Raw, error) {
	return a.post(ctx, "sendFriendRequest", "friend", "/api/friend/sendreq", map[string]any{
		"toid":      p.UserID,
		"msg":       p.Msg,
		"reqsrc":    30,
		"imei":      a.sess.IMEI,
		"language":  a.sess.Language,
		"srcParams": jsonString(map[string]any{"uidTo": p.UserID}),
	})
}

type UnblockUserParams struct {
	UserID string `json:"userId"`
}

// UnblockUser ports zca-js friend.unblockUser.
// POST {friend}/api/friend/unblock
func (a *API) UnblockUser(ctx context.Context, p UnblockUserParams) (Raw, error) {
	return a.post(ctx, "unblockUser", "friend", "/api/friend/unblock", map[string]any{
		"fid":  p.UserID,
		"imei": a.sess.IMEI,
	})
}

type UndoFriendRequestParams struct {
	FriendID string `json:"friendId"`
}

// UndoFriendRequest ports zca-js friend.undoFriendRequest.
// POST {friend}/api/friend/undo
func (a *API) UndoFriendRequest(ctx context.Context, p UndoFriendRequestParams) (Raw, error) {
	return a.post(ctx, "undoFriendRequest", "friend", "/api/friend/undo", map[string]any{
		"fid": p.FriendID,
	})
}

type UpdateCloseFriendParams struct {
	Fids   friendStrings `json:"fids"`
	Action *int          `json:"action"` // 1 = add (default), 0 = remove
}

// UpdateCloseFriend ports zca-js friend.updateCloseFriend.
// POST {friend}/api/friend/closefr/update (Zalo PC cmd 11421)
func (a *API) UpdateCloseFriend(ctx context.Context, p UpdateCloseFriendParams) (Raw, error) {
	action := 1
	if p.Action != nil {
		action = *p.Action
	}
	return a.post(ctx, "updateCloseFriend", "friend", "/api/friend/closefr/update", map[string]any{
		"fids":   friendList(p.Fids),
		"action": action,
	})
}

type VerifyFriendParams struct {
	FriendIDs        friendStrings `json:"friendIds"`
	PhonebookVersion int           `json:"phonebookVersion"` // default 0
	AvatarSize       int           `json:"avatarSize"`       // default 120
	Language         string        `json:"language"`         // default session language, then "vi"
}

// VerifyFriend ports zca-js friend.verifyFriend. The JS `options` object is
// flattened into the params struct.
// POST {profile}/api/social/friend/verify (Zalo PC cmd 11138)
func (a *API) VerifyFriend(ctx context.Context, p VerifyFriendParams) (Raw, error) {
	if len(p.FriendIDs) == 0 {
		return nil, fmt.Errorf("zalo_personal: verifyFriend: missing friendIds")
	}
	return a.post(ctx, "verifyFriend", "profile", "/api/social/friend/verify", map[string]any{
		"phonebook_version":   p.PhonebookVersion,
		"friend_pversion_map": friendPversionMap(p.FriendIDs),
		"avatar_size":         friendIntOr(p.AvatarSize, 120),
		"language":            a.friendLanguage(p.Language),
		"imei":                a.sess.IMEI,
	})
}
