package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"net/http"
	"os"
	"strings"
	"time"
)

func init() {
	register("changeAccountAvatar", "profile", (*API).ChangeAccountAvatar)
	register("deleteAvatar", "profile", (*API).DeleteAvatar)
	register("disableLimitSearchPhoneReminder", "profile", (*API).DisableLimitSearchPhoneReminder)
	register("fetchAccountInfo", "profile", (*API).FetchAccountInfo)
	register("getAvatarList", "profile", (*API).GetAvatarList)
	register("getAvatarUrlProfile", "profile", (*API).GetAvatarUrlProfile)
	register("getEmojiStatusConfig", "profile", (*API).GetEmojiStatusConfig)
	register("getEnterpriseProfiles", "profile", (*API).GetEnterpriseProfiles)
	register("getFullAvatar", "profile", (*API).GetFullAvatar)
	register("getMiniProfile", "profile", (*API).GetMiniProfile)
	register("getProfileExtra", "profile", (*API).GetProfileExtra)
	register("getProfileRank", "profile", (*API).GetProfileRank)
	register("getProfileVerificationStatus", "profile", (*API).GetProfileVerificationStatus)
	register("getSettings", "profile", (*API).GetSettings)
	register("getUserInfo", "profile", (*API).GetUserInfo)
	register("pushProfileVerificationMessage", "profile", (*API).PushProfileVerificationMessage)
	register("registerTrialBizAccount", "profile", (*API).RegisterTrialBizAccount)
	register("reuseAvatar", "profile", (*API).ReuseAvatar)
	register("updateProfile", "profile", (*API).UpdateProfile)
	register("updateProfileBio", "profile", (*API).UpdateProfileBio)
	register("updateProfileMode", "profile", (*API).UpdateProfileMode)
	register("updateSettings", "profile", (*API).UpdateSettings)
}

// Absolute hosts used by the profile domain (zca-js ZALO_DOMAINS). Variables
// so tests can point them at a fake server.
var (
	profileWPAChatBaseURL     = "https://wpa.chat.zalo.me"          // WPA_CHAT
	profileEmojiStatusBaseURL = "https://emoji-status.chat.zalo.me" // EMOJI_STATUS_FALLBACK
)

// Avatar sizes (zca-js AvatarSize).
const (
	AvatarSizeSmall      = 120
	AvatarSizeMedium     = 180
	AvatarSizeLarge      = 240
	AvatarSizeExtraLarge = 360
)

// profileIDList is a JSON argument zca-js accepts either as a single string
// or as an array of strings.
type profileIDList []string

func (l *profileIDList) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*l = nil
		return nil
	}
	if b[0] != '[' {
		s, err := profileIDString(b)
		if err != nil {
			return err
		}
		*l = profileIDList{s}
		return nil
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	out := make(profileIDList, 0, len(raw))
	for _, r := range raw {
		s, err := profileIDString(r)
		if err != nil {
			return err
		}
		out = append(out, s)
	}
	*l = out
	return nil
}

// profileIDString reads an id given as a JSON string or a numeric literal.
func profileIDString(b []byte) (string, error) {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var s string
		err := json.Unmarshal(b, &s)
		return s, err
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return "", err
	}
	return n.String(), nil
}

// profileList returns a non-nil slice, so an empty list is sent as [].
func profileList(l profileIDList) []string {
	if l == nil {
		return []string{}
	}
	return []string(l)
}

// profileOr is JS `v ?? def` for string arguments.
func profileOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func (a *API) profileReady() error {
	if a == nil || a.sess == nil {
		return fmt.Errorf("zalo_personal: API has no session")
	}
	return nil
}

// ChangeAccountAvatarParams are the arguments of changeAccountAvatar.
type ChangeAccountAvatarParams struct {
	FilePath string `json:"filePath"` // image file to upload
	// Width / Height override the image dimensions. When zero they are read
	// from the image header, and fall back to 1080 like the JS does.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
}

// ChangeAccountAvatar ports zca-js profile.changeAccountAvatar.
// POST (multipart) {file}/api/profile/upavatar
//
// zca-js gets the image metadata from a user-supplied imageMetadataGetter;
// here width/height come from the params or the image header and the size is
// the file length.
func (a *API) ChangeAccountAvatar(ctx context.Context, p ChangeAccountAvatarParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	if p.FilePath == "" {
		return nil, fmt.Errorf("zalo_personal: changeAccountAvatar: missing filePath")
	}
	data, err := os.ReadFile(p.FilePath)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: changeAccountAvatar: %w", err)
	}
	width, height := p.Width, p.Height
	if width == 0 || height == 0 {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			if width == 0 {
				width = cfg.Width
			}
			if height == 0 {
				height = cfg.Height
			}
		}
	}
	if width == 0 {
		width = 1080
	}
	if height == 0 {
		height = 1080
	}
	return a.doUpload(ctx, upload{
		Op: "changeAccountAvatar", Service: "file", Path: "/api/profile/upavatar",
		Payload: map[string]any{
			"avatarSize": 120,
			"clientId":   a.sess.UID + time.Now().Format("15:04 02/01/2006"),
			"language":   a.sess.Language,
			"metaData": jsonString(map[string]any{
				"origin":    map[string]any{"width": width, "height": height},
				"processed": map[string]any{"width": width, "height": height, "size": len(data)},
			}),
		},
		FieldName: "fileContent", FileName: "blob", MimeType: "image/jpeg", Data: data,
	})
}

// DeleteAvatarParams are the arguments of deleteAvatar.
type DeleteAvatarParams struct {
	PhotoId profileIDList `json:"photoId"` // one photo id or a list
}

// DeleteAvatar ports zca-js profile.deleteAvatar.
// GET {profile}/api/social/del-avatars
func (a *API) DeleteAvatar(ctx context.Context, p DeleteAvatarParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	del := make([]map[string]string, 0, len(p.PhotoId))
	for _, id := range p.PhotoId {
		del = append(del, map[string]string{"photoId": id})
	}
	return a.get(ctx, "deleteAvatar", "profile", "/api/social/del-avatars", map[string]any{
		"delPhotos": jsonString(del),
		"imei":      a.sess.IMEI,
	})
}

// DisableLimitSearchPhoneReminderParams are the arguments of
// disableLimitSearchPhoneReminder.
type DisableLimitSearchPhoneReminderParams struct {
	Uid string `json:"uid"` // defaults to the own uid
}

// DisableLimitSearchPhoneReminder ports zca-js profile.disableLimitSearchPhoneReminder.
// POST {profile}/api/social/profile/biz-off-remind
func (a *API) DisableLimitSearchPhoneReminder(ctx context.Context, p DisableLimitSearchPhoneReminderParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	return a.post(ctx, "disableLimitSearchPhoneReminder", "profile", "/api/social/profile/biz-off-remind", map[string]any{
		"uid": profileOr(p.Uid, a.sess.UID),
	})
}

// FetchAccountInfoParams are the (empty) arguments of fetchAccountInfo.
type FetchAccountInfoParams struct{}

// FetchAccountInfo ports zca-js profile.fetchAccountInfo.
// GET {profile}/api/social/profile/me-v2 (no params)
func (a *API) FetchAccountInfo(ctx context.Context, _ FetchAccountInfoParams) (Raw, error) {
	return a.do(ctx, req{
		Op: "fetchAccountInfo", Service: "profile", Path: "/api/social/profile/me-v2",
		Method: http.MethodGet, NoParams: true,
	})
}

// GetAvatarListParams are the arguments of getAvatarList.
type GetAvatarListParams struct {
	Count int `json:"count"` // default 50
	Page  int `json:"page"`  // default 1
}

// GetAvatarList ports zca-js profile.getAvatarList.
// GET {profile}/api/social/avatar-list
func (a *API) GetAvatarList(ctx context.Context, p GetAvatarListParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	count, page := p.Count, p.Page
	if count == 0 {
		count = 50
	}
	if page == 0 {
		page = 1
	}
	return a.get(ctx, "getAvatarList", "profile", "/api/social/avatar-list", map[string]any{
		"page":    page,
		"albumId": "0",
		"count":   count,
		"imei":    a.sess.IMEI,
	})
}

// GetAvatarUrlProfileParams are the arguments of getAvatarUrlProfile.
type GetAvatarUrlProfileParams struct {
	FriendIds  profileIDList `json:"friendIds"`  // one id or a list
	AvatarSize int           `json:"avatarSize"` // default 240 (AvatarSizeLarge)
}

// GetAvatarUrlProfile ports zca-js profile.getAvatarUrlProfile.
// GET {profile}/api/social/profile/avatar-url
func (a *API) GetAvatarUrlProfile(ctx context.Context, p GetAvatarUrlProfileParams) (Raw, error) {
	size := p.AvatarSize
	if size == 0 {
		size = AvatarSizeLarge
	}
	return a.get(ctx, "getAvatarUrlProfile", "profile", "/api/social/profile/avatar-url", map[string]any{
		"friend_ids":  profileList(p.FriendIds),
		"avatar_size": size,
		"srcReq":      -1,
	})
}

// GetEmojiStatusConfigParams are the arguments of getEmojiStatusConfig.
type GetEmojiStatusConfigParams struct {
	Version int `json:"version"` // default 0
}

// GetEmojiStatusConfig ports zca-js profile.getEmojiStatusConfig.
// GET {emoji_stt}/api/v1/emoji-status/resource-config (falls back to
// https://emoji-status.chat.zalo.me when the service map has no emoji_stt)
func (a *API) GetEmojiStatusConfig(ctx context.Context, p GetEmojiStatusConfigParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	r := req{
		Op: "getEmojiStatusConfig", Service: "emoji_stt", Path: "/api/v1/emoji-status/resource-config",
		Method: http.MethodGet, Payload: map[string]any{"version": p.Version},
	}
	if getServiceURL(a.sess, "emoji_stt") == "" {
		r.BaseURL = profileEmojiStatusBaseURL
	}
	return a.do(ctx, r)
}

// GetEnterpriseProfilesParams are the arguments of getEnterpriseProfiles.
type GetEnterpriseProfilesParams struct {
	Uids profileIDList `json:"uids"` // one uid or a list
}

// GetEnterpriseProfiles ports zca-js profile.getEnterpriseProfiles.
// POST {profile}/api/enterprise/profiles
func (a *API) GetEnterpriseProfiles(ctx context.Context, p GetEnterpriseProfilesParams) (Raw, error) {
	return a.post(ctx, "getEnterpriseProfiles", "profile", "/api/enterprise/profiles", map[string]any{
		"uids": profileList(p.Uids),
	})
}

// GetFullAvatarParams are the arguments of getFullAvatar.
type GetFullAvatarParams struct {
	FriendId string `json:"friendId"`
}

// GetFullAvatar ports zca-js profile.getFullAvatar.
// GET {profile}/api/social/profile/avatar
func (a *API) GetFullAvatar(ctx context.Context, p GetFullAvatarParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	var fid any
	if p.FriendId != "" {
		fid = p.FriendId
	}
	return a.get(ctx, "getFullAvatar", "profile", "/api/social/profile/avatar", map[string]any{
		"fid":  fid,
		"imei": a.sess.IMEI,
	})
}

// GetMiniProfileParams are the arguments of getMiniProfile.
type GetMiniProfileParams struct {
	FriendIds  profileIDList `json:"friendIds"`
	AvatarSize int           `json:"avatarSize"` // default 120
}

// GetMiniProfile ports zca-js profile.getMiniProfile.
// POST {profile}/api/social/friend/getminiprofiles
//
// Like the JS, an empty id list returns {} without a request.
func (a *API) GetMiniProfile(ctx context.Context, p GetMiniProfileParams) (Raw, error) {
	if len(p.FriendIds) == 0 {
		return Raw(`{}`), nil
	}
	size := p.AvatarSize
	if size == 0 {
		size = AvatarSizeSmall
	}
	return a.post(ctx, "getMiniProfile", "profile", "/api/social/friend/getminiprofiles", map[string]any{
		"friend_ids":  []string(p.FriendIds),
		"avatar_size": size,
		"incInvalid":  1,
		"srcReq":      -1,
	})
}

// GetProfileExtraParams are the arguments of getProfileExtra.
type GetProfileExtraParams struct {
	ProfileId string `json:"profileId"` // defaults to the own uid
}

// GetProfileExtra ports zca-js profile.getProfileExtra.
// GET {profile}/api/social/profile/extra
func (a *API) GetProfileExtra(ctx context.Context, p GetProfileExtraParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	return a.get(ctx, "getProfileExtra", "profile", "/api/social/profile/extra", map[string]any{
		"profile_id": profileOr(p.ProfileId, a.sess.UID),
		"imei":       a.sess.IMEI,
	})
}

// GetProfileRankParams are the arguments of getProfileRank.
type GetProfileRankParams struct {
	ProfileId string `json:"profileId"` // defaults to the own uid
}

// GetProfileRank ports zca-js profile.getProfileRank.
// GET {profile}/api/social/profile/getrank
func (a *API) GetProfileRank(ctx context.Context, p GetProfileRankParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	return a.get(ctx, "getProfileRank", "profile", "/api/social/profile/getrank", map[string]any{
		"profile_id": profileOr(p.ProfileId, a.sess.UID),
		"imei":       a.sess.IMEI,
	})
}

// GetProfileVerificationStatusParams are the (empty) arguments of
// getProfileVerificationStatus.
type GetProfileVerificationStatusParams struct{}

// GetProfileVerificationStatus ports zca-js profile.getProfileVerificationStatus.
// GET {profile}/api/social/profile/verification/status
func (a *API) GetProfileVerificationStatus(ctx context.Context, _ GetProfileVerificationStatusParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	return a.get(ctx, "getProfileVerificationStatus", "profile", "/api/social/profile/verification/status", map[string]any{
		"imei": a.sess.IMEI,
	})
}

// GetSettingsParams are the (empty) arguments of getSettings.
type GetSettingsParams struct{}

// GetSettings ports zca-js profile.getSettings.
// GET https://wpa.chat.zalo.me/api/setting/me
func (a *API) GetSettings(ctx context.Context, _ GetSettingsParams) (Raw, error) {
	return a.do(ctx, req{
		Op: "getSettings", BaseURL: profileWPAChatBaseURL, Path: "/api/setting/me",
		Method: http.MethodGet, Payload: map[string]any{},
	})
}

// GetUserInfoParams are the arguments of getUserInfo.
type GetUserInfoParams struct {
	UserId     profileIDList `json:"userId"`     // one user id or a list
	AvatarSize int           `json:"avatarSize"` // default 120 (AvatarSizeSmall)
	// PhonebookVersion is zca-js ctx.extraVer.phonebook (server info
	// extra_ver), which the Go Session does not keep. Omitted from the
	// payload when nil.
	PhonebookVersion *int64 `json:"phonebookVersion,omitempty"`
}

// GetUserInfo ports zca-js profile.getUserInfo.
// POST {profile}/api/social/friend/getprofiles/v2
//
// Ids without a "_<version>" suffix get "_0". Profiles come back under
// `changed_profiles`, keyed by the plain uid.
func (a *API) GetUserInfo(ctx context.Context, p GetUserInfoParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	if len(p.UserId) == 0 || (len(p.UserId) == 1 && p.UserId[0] == "") {
		return nil, fmt.Errorf("zalo_personal: getUserInfo: missing user id")
	}
	ids := make([]string, 0, len(p.UserId))
	for _, id := range p.UserId {
		if !strings.Contains(id, "_") {
			id += "_0"
		}
		ids = append(ids, id)
	}
	size := p.AvatarSize
	if size == 0 {
		size = AvatarSizeSmall
	}
	var phonebook any
	if p.PhonebookVersion != nil {
		phonebook = *p.PhonebookVersion
	}
	return a.post(ctx, "getUserInfo", "profile", "/api/social/friend/getprofiles/v2", map[string]any{
		"phonebook_version":   phonebook,
		"friend_pversion_map": ids,
		"avatar_size":         size,
		"language":            a.sess.Language,
		"show_online_status":  1,
		"imei":                a.sess.IMEI,
	})
}

// PushProfileVerificationMessageParams are the options of
// pushProfileVerificationMessage.
type PushProfileVerificationMessageParams struct {
	Uid       string `json:"uid"`       // defaults to the own uid
	GroupName string `json:"groupName"` // default ""
	Type      int    `json:"type"`      // default 0
}

// PushProfileVerificationMessage ports zca-js profile.pushProfileVerificationMessage.
// POST {profile}/api/social/ekyc/push-oa
func (a *API) PushProfileVerificationMessage(ctx context.Context, p PushProfileVerificationMessageParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	return a.post(ctx, "pushProfileVerificationMessage", "profile", "/api/social/ekyc/push-oa", map[string]any{
		"uid":       profileOr(p.Uid, a.sess.UID),
		"groupName": p.GroupName,
		"type":      p.Type,
	})
}

// RegisterTrialBizAccountParams are the arguments of registerTrialBizAccount.
type RegisterTrialBizAccountParams struct {
	Uid string `json:"uid"` // defaults to the own uid
}

// RegisterTrialBizAccount ports zca-js profile.registerTrialBizAccount.
// POST {profile}/api/social/profile/biz-register-trial-v2
func (a *API) RegisterTrialBizAccount(ctx context.Context, p RegisterTrialBizAccountParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	return a.post(ctx, "registerTrialBizAccount", "profile", "/api/social/profile/biz-register-trial-v2", map[string]any{
		"uid":      profileOr(p.Uid, a.sess.UID),
		"language": profileOr(a.sess.Language, "vi"),
	})
}

// ReuseAvatarParams are the arguments of reuseAvatar.
type ReuseAvatarParams struct {
	PhotoId string `json:"photoId"`
}

// ReuseAvatar ports zca-js profile.reuseAvatar.
// GET {profile}/api/social/reuse-avatar
func (a *API) ReuseAvatar(ctx context.Context, p ReuseAvatarParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	var photo any
	if p.PhotoId != "" {
		photo = p.PhotoId
	}
	return a.get(ctx, "reuseAvatar", "profile", "/api/social/reuse-avatar", map[string]any{
		"photoId":      photo,
		"isPostSocial": 0,
		"imei":         a.sess.IMEI,
	})
}

// UpdateProfileInfo is the `profile` part of updateProfile.
type UpdateProfileInfo struct {
	Name   string `json:"name"`
	Dob    string `json:"dob"`    // "YYYY-MM-DD"
	Gender *int   `json:"gender"` // zca-js Gender: 0 male, 1 female
}

// UpdateProfileBiz is the optional `biz` part of updateProfile.
type UpdateProfileBiz struct {
	Cate        *int    `json:"cate"` // zca-js BusinessCategory
	Description *string `json:"description"`
	Address     *string `json:"address"`
	Website     *string `json:"website"`
	Email       *string `json:"email"`
}

// UpdateProfileParams is the payload of updateProfile.
type UpdateProfileParams struct {
	Profile *UpdateProfileInfo `json:"profile"`
	Biz     *UpdateProfileBiz  `json:"biz"`
}

// UpdateProfile ports zca-js profile.updateProfile.
// POST {profile}/api/social/profile/update
//
// `profile` and `biz` are sent as stringified JSON; unset biz fields are
// left out, so a call without biz sends biz = "{}".
func (a *API) UpdateProfile(ctx context.Context, p UpdateProfileParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	if p.Profile == nil {
		return nil, fmt.Errorf("zalo_personal: updateProfile: missing profile")
	}
	profile := map[string]any{"name": p.Profile.Name, "dob": p.Profile.Dob}
	if p.Profile.Gender != nil {
		profile["gender"] = *p.Profile.Gender
	}
	biz := map[string]any{}
	if b := p.Biz; b != nil {
		if b.Description != nil {
			biz["desc"] = *b.Description
		}
		if b.Cate != nil {
			biz["cate"] = *b.Cate
		}
		if b.Address != nil {
			biz["addr"] = *b.Address
		}
		if b.Website != nil {
			biz["website"] = *b.Website
		}
		if b.Email != nil {
			biz["email"] = *b.Email
		}
	}
	return a.post(ctx, "updateProfile", "profile", "/api/social/profile/update", map[string]any{
		"profile":  jsonString(profile),
		"biz":      jsonString(biz),
		"language": a.sess.Language,
	})
}

// UpdateProfileBioParams are the arguments of updateProfileBio.
type UpdateProfileBioParams struct {
	Status string `json:"status"` // the new bio text
}

// UpdateProfileBio ports zca-js profile.updateProfileBio.
// POST {profile}/api/social/profile/status
//
// The JS sends the encrypted params twice: in the query string and in the
// form body. Both are reproduced.
func (a *API) UpdateProfileBio(ctx context.Context, p UpdateProfileBioParams) (Raw, error) {
	if err := a.profileReady(); err != nil {
		return nil, err
	}
	payload := map[string]any{"status": p.Status}
	enc, err := encryptPayload(a.sess, payload)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: encrypt updateProfileBio payload: %w", err)
	}
	return a.do(ctx, req{
		Op: "updateProfileBio", Service: "profile", Path: "/api/social/profile/status",
		Method: http.MethodPost, Payload: payload, Query: map[string]any{"params": enc},
	})
}

// UpdateProfileModeParams are the arguments of updateProfileMode.
type UpdateProfileModeParams struct {
	Mode int `json:"mode"`
}

// UpdateProfileMode ports zca-js profile.updateProfileMode.
// GET {profile}/api/social/profile/mode
func (a *API) UpdateProfileMode(ctx context.Context, p UpdateProfileModeParams) (Raw, error) {
	return a.get(ctx, "updateProfileMode", "profile", "/api/social/profile/mode", map[string]any{"mode": p.Mode})
}

// Setting keys accepted by UpdateSettings (zca-js UpdateSettingsType).
const (
	SettingViewBirthday             = "view_birthday"
	SettingShowOnlineStatus         = "show_online_status"
	SettingDisplaySeenStatus        = "display_seen_status"
	SettingReceiveMessage           = "receive_message"
	SettingAcceptCall               = "accept_stranger_call"
	SettingAddFriendViaPhone        = "add_friend_via_phone"
	SettingAddFriendViaQR           = "add_friend_via_qr"
	SettingAddFriendViaGroup        = "add_friend_via_group"
	SettingAddFriendViaContact      = "add_friend_via_contact"
	SettingDisplayOnRecommendFriend = "display_on_recommend_friend"
	SettingArchivedChat             = "archivedChatStatus"
	SettingQuickMessage             = "quickMessageStatus"
)

// UpdateSettingsParams are the arguments of updateSettings.
type UpdateSettingsParams struct {
	Type  string `json:"type"` // one of the Setting* keys
	Value int    `json:"value"`
}

// UpdateSettings ports zca-js profile.updateSettings.
// GET https://wpa.chat.zalo.me/api/setting/update
//
// The payload is {<type>: value}.
func (a *API) UpdateSettings(ctx context.Context, p UpdateSettingsParams) (Raw, error) {
	if p.Type == "" {
		return nil, fmt.Errorf("zalo_personal: updateSettings: missing type")
	}
	return a.do(ctx, req{
		Op: "updateSettings", BaseURL: profileWPAChatBaseURL, Path: "/api/setting/update",
		Method: http.MethodGet, Payload: map[string]any{p.Type: p.Value},
	})
}
