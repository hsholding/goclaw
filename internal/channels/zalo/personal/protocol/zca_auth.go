package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func init() {
	// @softtynet/zca-js dist/apis/auth (14 APIs).
	register("decryptGids", "auth", (*API).DecryptGids)
	register("encryptGids", "auth", (*API).EncryptGids)
	register("exportSession", "auth", (*API).ExportSession)
	register("getContext", "auth", (*API).GetContext)
	register("getCookie", "auth", (*API).GetCookie)
	register("getListDevice", "auth", (*API).GetListDevice)
	register("getNoisedIds", "auth", (*API).GetNoisedIds)
	register("getOwnId", "auth", (*API).GetOwnId)
	register("getQR", "auth", (*API).GetQR)
	register("keepAlive", "auth", (*API).KeepAlive)
	register("lostFocus", "auth", (*API).LostFocus)
	register("scanURL", "auth", (*API).ScanURL)
	register("updateActiveStatus", "auth", (*API).UpdateActiveStatus)
	register("updateLang", "auth", (*API).UpdateLang)
	// Fork-only identity APIs (zca-js 3.0.1 fork HS).
	register("decodeGlobalId", "auth", (*API).DecodeGlobalId)
	register("resolveGlobalId", "auth", (*API).ResolveGlobalId)
	register("resolveIdentity", "auth", (*API).ResolveIdentity)
}

// authZwidBaseURL is the fallback host of getNoisedIds (zca-js
// ZALO_DOMAINS.ZWID_API). A variable so tests can point it at a fake server.
var authZwidBaseURL = "https://zwid.api.zalo.me"

// authIDList is a JSON argument zca-js accepts either as a single string or
// as an array of strings.
type authIDList []string

func (l *authIDList) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*l = nil
		return nil
	}
	if b[0] != '[' {
		var one json.Number
		if err := json.Unmarshal(b, &one); err == nil {
			*l = authIDList{one.String()}
			return nil
		}
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*l = authIDList{s}
		return nil
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	out := make(authIDList, 0, len(raw))
	for _, r := range raw {
		var s string
		if err := json.Unmarshal(r, &s); err != nil {
			// numeric literal: keep its digits verbatim
			s = strings.TrimSpace(string(r))
		}
		out = append(out, s)
	}
	*l = out
	return nil
}

// authJSON marshals a locally built result.
func authJSON(v any) (Raw, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return Raw(b), nil
}

// authTruthy renders a decoded JSON scalar the way JS `String(v)` would, and
// returns "" for JS-falsy values (null, "", 0, false).
func authTruthy(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		if s := t.String(); s != "0" {
			return s
		}
		return ""
	case bool:
		if t {
			return "true"
		}
		return ""
	case float64:
		if t == 0 {
			return ""
		}
		return fmt.Sprint(t)
	default:
		return fmt.Sprint(t)
	}
}

// authDecodeObject decodes a JSON object keeping big numbers intact.
func authDecodeObject(raw []byte) map[string]any {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil
	}
	return m
}

// --- gid encrypt / decrypt ---

// DecryptGidsParams are the arguments of decryptGids.
type DecryptGidsParams struct {
	Gids authIDList `json:"gids"` // one Global ID or a list
}

// DecryptGids ports zca-js auth.decryptGids.
// POST {profile}/api/gid/decrypt (Zalo PC cmd 12054, getUidFromGlobalNoiseId)
//
// softty sends this as GET; the fork (decodeGlobalId) and Ant CRM verified
// POST in production, so POST is used here. The payload keeps softty's keys
// {globalUids, gids, imei}. The response is returned raw (the uid map sits
// one level deep in `data`; DecodeGlobalId unwraps it).
func (a *API) DecryptGids(ctx context.Context, p DecryptGidsParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	if len(p.Gids) == 0 {
		return nil, fmt.Errorf("zalo_personal: decryptGids: missing gids")
	}
	gids := []string(p.Gids)
	return a.post(ctx, "decryptGids", "profile", "/api/gid/decrypt", map[string]any{
		"globalUids": jsonString(gids),
		"gids":       gids,
		"imei":       a.sess.IMEI,
	})
}

// EncryptGidsParams are the arguments of encryptGids.
type EncryptGidsParams struct {
	Uids authIDList `json:"uids"`
}

// EncryptGids ports zca-js auth.encryptGids.
// POST {profile}/api/gid/encrypt (Zalo PC cmd 12053)
//
// softty sends this as GET; POST with {noiseUids: [plain uid, ...]} is the
// shape verified in production (fork / Ant CRM). Uids are normalised first
// ("uid:" prefix and "_<n>" suffix stripped). With no uids the JS returns
// {data: {}} without a request, and so does this. The response is raw.
func (a *API) EncryptGids(ctx context.Context, p EncryptGidsParams) (Raw, error) {
	uids := make([]string, 0, len(p.Uids))
	for _, id := range p.Uids {
		if id = normalizeUserID(id); id != "" {
			uids = append(uids, id)
		}
	}
	if len(uids) == 0 {
		return Raw(`{"data":{}}`), nil
	}
	return a.post(ctx, "encryptGids", "profile", "/api/gid/encrypt", map[string]any{
		"noiseUids": uids,
	})
}

// DecodeGlobalIdParams are the arguments of decodeGlobalId.
type DecodeGlobalIdParams struct {
	GlobalIds authIDList `json:"globalIds"` // one globalId or a list
}

// DecodeGlobalId ports zca-js (fork) auth.decodeGlobalId.
// POST {profile}/api/gid/decrypt
//
// Payload {globalUids: JSON.stringify(list)}. Like the JS, the `data` layer
// Zalo wraps around the map is removed, so the result is {globalId: uid} for
// the CURRENT session (a globalId maps to a different uid on another account).
func (a *API) DecodeGlobalId(ctx context.Context, p DecodeGlobalIdParams) (Raw, error) {
	if len(p.GlobalIds) == 0 {
		return nil, fmt.Errorf("zalo_personal: decodeGlobalId: missing globalIds")
	}
	raw, err := a.post(ctx, "decodeGlobalId", "profile", "/api/gid/decrypt", map[string]any{
		"globalUids": jsonString([]string(p.GlobalIds)),
	})
	if err != nil {
		return nil, err
	}
	var wrap struct {
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &wrap) == nil {
		if d := bytes.TrimSpace(wrap.Data); len(d) > 0 && (d[0] == '{' || d[0] == '[') {
			return Raw(d), nil
		}
	}
	return raw, nil
}

// authDecodeOne resolves a single globalId to this session's uid ("" when
// Zalo returns none).
func (a *API) authDecodeOne(ctx context.Context, gid string) (string, error) {
	raw, err := a.DecodeGlobalId(ctx, DecodeGlobalIdParams{GlobalIds: authIDList{gid}})
	if err != nil {
		return "", err
	}
	return authTruthy(authDecodeObject(raw)[gid]), nil
}

// ResolveGlobalIdParams are the arguments of resolveGlobalId.
type ResolveGlobalIdParams struct {
	GlobalId string `json:"globalId"`
}

// ResolveGlobalId ports zca-js (fork) auth.resolveGlobalId.
// POST {profile}/api/gid/decrypt, then GET {profile}/api/social/group/members
//
// Returns {globalId, uid, displayName, zaloName, avatar}; uid is null when the
// globalId does not resolve on this account. The profile lookup
// (getGroupMembersInfo) is best-effort: its failure leaves the names empty.
func (a *API) ResolveGlobalId(ctx context.Context, p ResolveGlobalIdParams) (Raw, error) {
	gid := p.GlobalId
	uid, err := a.authDecodeOne(ctx, gid)
	if err != nil {
		return nil, err
	}
	if uid == "" {
		return authJSON(map[string]any{"globalId": gid, "uid": nil, "displayName": "", "zaloName": "", "avatar": ""})
	}
	var prof GroupMemberInfo
	if profiles, err := FetchMemberProfiles(ctx, a.sess, []string{uid}); err == nil {
		if got, ok := profiles[normalizeUserID(uid)]; ok {
			prof = got
		} else {
			for _, got := range profiles {
				prof = got
				break
			}
		}
	}
	return authJSON(map[string]any{
		"globalId":    gid,
		"uid":         uid,
		"displayName": prof.DisplayName,
		"zaloName":    prof.ZaloName,
		"avatar":      prof.Avatar,
	})
}

// ResolveIdentityParams are the arguments of resolveIdentity.
type ResolveIdentityParams struct {
	GlobalId string `json:"globalId"`
}

// Status values of ResolveIdentity.
const (
	IdentityResolved           = "RESOLVED"            // uid found and its globalId matches the input
	IdentityAmbiguous          = "AMBIGUOUS"           // uid found but its globalId differs: do not merge / send
	IdentityResolvedUnverified = "RESOLVED_UNVERIFIED" // uid found, profile could not confirm it
	IdentityNotVisibleOnNick   = "NOT_VISIBLE_ON_NICK" // this account cannot see that person
	IdentityDecodeFailed       = "DECODE_FAILED"       // decodeGlobalId failed (or empty input)
)

// ResolveIdentity ports zca-js (fork) auth.resolveIdentity.
// POST {profile}/api/gid/decrypt, then POST {profile}/api/social/friend/getprofiles/v2
//
// Resolves a globalId to the uid of the logged-in account and VERIFIES it by
// reading the profile back (getUserInfo) and comparing its globalId with the
// input. Failures are reported in `status` / `error`, never as a Go error.
// Result: {globalId, status, uid, verified, backGlobalId?, displayName,
// zaloName, avatar, phoneNumber, accountType, resolvedAt, error?}.
func (a *API) ResolveIdentity(ctx context.Context, p ResolveIdentityParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	gid := strings.TrimSpace(p.GlobalId)
	out := map[string]any{
		"globalId": gid, "uid": nil, "verified": false,
		"displayName": "", "zaloName": "", "avatar": "", "phoneNumber": "", "accountType": "",
		"resolvedAt": time.Now().UnixMilli(),
	}
	if gid == "" {
		out["status"], out["error"] = IdentityDecodeFailed, "empty globalId"
		return authJSON(out)
	}

	// Step 1: globalId -> uid on this account.
	uid, err := a.authDecodeOne(ctx, gid)
	if err != nil {
		out["status"], out["error"] = IdentityDecodeFailed, err.Error()
		return authJSON(out)
	}
	if uid == "" {
		out["status"] = IdentityNotVisibleOnNick
		return authJSON(out)
	}
	out["uid"] = uid

	// Step 2: uid -> profile, and round-trip check of its globalId.
	// Same request as profile.getUserInfo(uid); issued here directly so this
	// file does not depend on zca_profile.go.
	raw, err := a.post(ctx, "resolveIdentity", "profile", "/api/social/friend/getprofiles/v2", map[string]any{
		"friend_pversion_map": []string{authVersionedID(uid)},
		"avatar_size":         120,
		"language":            a.sess.Language,
		"show_online_status":  1,
		"imei":                a.sess.IMEI,
	})
	if err != nil {
		out["status"], out["error"] = IdentityResolvedUnverified, err.Error()
		return authJSON(out)
	}
	profile := authPickProfile(raw, uid)

	backGid := authTruthy(profile["globalId"])
	verified := backGid == gid
	switch {
	case verified:
		out["status"] = IdentityResolved
	case backGid != "":
		out["status"] = IdentityAmbiguous
	default:
		out["status"] = IdentityResolvedUnverified
	}
	out["verified"] = verified
	if backGid != "" {
		out["backGlobalId"] = backGid // real globalId of the uid, for AMBIGUOUS cases
	}
	zaloName := authTruthy(profile["zaloName"])
	displayName := authTruthy(profile["displayName"])
	if displayName == "" {
		displayName = zaloName
	}
	out["displayName"] = displayName
	out["zaloName"] = zaloName
	out["avatar"] = authTruthy(profile["avatar"])
	out["phoneNumber"] = authTruthy(profile["phoneNumber"])
	if authTruthy(profile["bizPkg"]) != "" {
		out["accountType"] = "business"
	} else {
		out["accountType"] = "personal"
	}
	out["resolvedAt"] = time.Now().UnixMilli()
	return authJSON(out)
}

// authVersionedID appends "_0" unless the id already carries a version.
func authVersionedID(id string) string {
	if strings.Contains(id, "_") {
		return id
	}
	return id + "_0"
}

// authPickProfile returns changed_profiles[uid], or the first profile of the
// object when that key is absent (JS Object.values(cp)[0]). Never nil.
func authPickProfile(raw []byte, uid string) map[string]any {
	var wrap struct {
		Changed json.RawMessage `json:"changed_profiles"`
	}
	empty := map[string]any{}
	if json.Unmarshal(raw, &wrap) != nil || len(wrap.Changed) == 0 {
		return empty
	}
	var byID map[string]json.RawMessage
	if json.Unmarshal(wrap.Changed, &byID) != nil || len(byID) == 0 {
		return empty
	}
	if v, ok := byID[uid]; ok {
		if m := authDecodeObject(v); m != nil {
			return m
		}
	}
	// First key in document order.
	dec := json.NewDecoder(bytes.NewReader(wrap.Changed))
	if _, err := dec.Token(); err != nil { // '{'
		return empty
	}
	if tok, err := dec.Token(); err == nil {
		if key, ok := tok.(string); ok {
			if m := authDecodeObject(byID[key]); m != nil {
				return m
			}
		}
	}
	return empty
}

// --- local (no network) ---

// ExportSessionParams are the (empty) arguments of exportSession.
type ExportSessionParams struct{}

// ExportSession ports zca-js auth.exportSession.
// LOCAL (no request): {uid, imei, userAgent, language, cookie} in the
// Credentials shape accepted by login.
func (a *API) ExportSession(_ context.Context, _ ExportSessionParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	lang := a.sess.Language
	if lang == "" {
		lang = "vi"
	}
	var cookie any = []Cookie{}
	if hc := a.authCookies(); len(hc) > 0 {
		cookie = NewHTTPCookies(hc)
	}
	return authJSON(map[string]any{
		"uid":       a.sess.UID,
		"imei":      a.sess.IMEI,
		"userAgent": a.sess.UserAgent,
		"language":  lang,
		"cookie":    cookie,
	})
}

// authCookies lists the session cookies for the Zalo chat base URL.
func (a *API) authCookies() []*http.Cookie {
	if a.sess.CookieJar == nil {
		return nil
	}
	return a.sess.CookieJar.Cookies(&DefaultBaseURL)
}

// GetContextParams are the (empty) arguments of getContext.
type GetContextParams struct{}

// GetContext ports zca-js auth.getContext.
// LOCAL (no request): the JS returns its whole context object; the Go port
// returns {uid, imei, userAgent, language, apiType, apiVersion} and never the
// secret key.
func (a *API) GetContext(_ context.Context, _ GetContextParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	return authJSON(map[string]any{
		"uid":        a.sess.UID,
		"imei":       a.sess.IMEI,
		"userAgent":  a.sess.UserAgent,
		"language":   a.sess.Language,
		"apiType":    DefaultAPIType,
		"apiVersion": a.sess.apiVersion(),
	})
}

// GetCookieParams are the (empty) arguments of getCookie.
type GetCookieParams struct{}

// GetCookie ports zca-js auth.getCookie.
// LOCAL (no request): the JS returns its CookieJar object; the Go port
// returns the Cookie header string ("a=1; b=2") as a JSON string.
func (a *API) GetCookie(_ context.Context, _ GetCookieParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	hc := a.authCookies()
	parts := make([]string, 0, len(hc))
	for _, c := range hc {
		parts = append(parts, c.Name+"="+c.Value)
	}
	return authJSON(strings.Join(parts, "; "))
}

// GetOwnIdParams are the (empty) arguments of getOwnId.
type GetOwnIdParams struct{}

// GetOwnId ports zca-js auth.getOwnId.
// LOCAL (no request): the session UID as a JSON string.
func (a *API) GetOwnId(_ context.Context, _ GetOwnIdParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	return authJSON(a.sess.UID)
}

// --- network ---

// GetListDeviceParams are the (empty) arguments of getListDevice.
type GetListDeviceParams struct{}

// GetListDevice ports zca-js auth.getListDevice.
// GET {aext}/api/devices/linked
func (a *API) GetListDevice(ctx context.Context, _ GetListDeviceParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	return a.get(ctx, "getListDevice", "aext", "/api/devices/linked", map[string]any{"imei": a.sess.IMEI})
}

// GetNoisedIdsParams are the arguments of getNoisedIds.
type GetNoisedIdsParams struct {
	Fids authIDList `json:"fids"` // plain numeric user ids (mobile ZDB)
	Gids authIDList `json:"gids"` // plain numeric group ids
}

// GetNoisedIds ports zca-js auth.getNoisedIds.
// GET {profile}/api/znoise (Zalo PC cmd 12390, getNoisedUids); on failure
// falls back to POST https://zwid.api.zalo.me/api/znoise, and reports the
// primary error if the fallback fails too.
//
// Ids are sent as JSON numbers. The response is reshaped like the JS does:
// {fids: [...], gids: [...]} as strings aligned with the inputs, "" for
// missing / "0" entries, and the leading "g" removed from group ids.
func (a *API) GetNoisedIds(ctx context.Context, p GetNoisedIdsParams) (Raw, error) {
	payload := map[string]any{
		"fids": authNumericIDs(p.Fids),
		"gids": authNumericIDs(p.Gids),
	}
	raw, err := a.get(ctx, "getNoisedIds", "profile", "/api/znoise", payload)
	if err != nil {
		var fbErr error
		raw, fbErr = a.do(ctx, req{
			Op: "getNoisedIds", BaseURL: authZwidBaseURL, Path: "/api/znoise",
			Method: http.MethodPost, Payload: payload,
		})
		if fbErr != nil {
			return nil, err
		}
	}
	data := authDecodeObject(raw)
	return authJSON(map[string]any{
		"fids": authNormalizeNoised(data["fids"], len(p.Fids), false),
		"gids": authNormalizeNoised(data["gids"], len(p.Gids), true),
	})
}

// authNumericIDs is JS ids.map(id => Number.parseInt(String(id), 10)), minus
// the precision loss: the leading integer of each id as a JSON number, null
// when there is none (JSON.stringify(NaN)).
func authNumericIDs(ids []string) []any {
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		s := strings.TrimSpace(id)
		end := 0
		if end < len(s) && (s[end] == '-' || s[end] == '+') {
			end++
		}
		start := end
		for end < len(s) && s[end] >= '0' && s[end] <= '9' {
			end++
		}
		if end == start {
			out = append(out, nil)
			continue
		}
		out = append(out, json.Number(strings.TrimPrefix(s[:end], "+")))
	}
	return out
}

func authNormalizeNoised(list any, expected int, stripGroupPrefix bool) []string {
	arr, _ := list.([]any)
	out := make([]string, 0, expected)
	for i := 0; i < expected; i++ {
		v := ""
		if i < len(arr) && arr[i] != nil {
			switch t := arr[i].(type) {
			case string:
				v = t
			case json.Number:
				v = t.String()
			default:
				v = fmt.Sprint(t)
			}
		}
		if stripGroupPrefix {
			v = strings.TrimPrefix(v, "g")
		}
		if v == "0" {
			v = ""
		}
		out = append(out, v)
	}
	return out
}

// GetQRParams are the arguments of getQR.
type GetQRParams struct {
	UserId authIDList `json:"userId"` // one user id or a list
}

// GetQR ports zca-js auth.getQR.
// POST {friend}/api/friend/mget-qr
func (a *API) GetQR(ctx context.Context, p GetQRParams) (Raw, error) {
	fids := []string(p.UserId)
	if fids == nil {
		fids = []string{}
	}
	return a.post(ctx, "getQR", "friend", "/api/friend/mget-qr", map[string]any{"fids": fids})
}

// KeepAliveParams are the (empty) arguments of keepAlive.
type KeepAliveParams struct{}

// KeepAlive ports zca-js auth.keepAlive.
// GET {chat}/keepalive (Zalo PC cmd 11770)
//
// The fork resolves this response as NOT encrypted (utils.resolve(response,
// undefined, false)) while softty decrypts it; the production-proven fork
// behaviour is followed, so `data` is returned verbatim.
func (a *API) KeepAlive(ctx context.Context, _ KeepAliveParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	return a.do(ctx, req{
		Op: "keepAlive", Service: "chat", Path: "/keepalive", Method: http.MethodGet,
		Payload: map[string]any{"imei": a.sess.IMEI}, Plain: true,
	})
}

// LostFocusParams are the (empty) arguments of lostFocus.
type LostFocusParams struct{}

// LostFocus ports zca-js auth.lostFocus.
// POST {profile}/api/social/profile/changefgtobg
func (a *API) LostFocus(ctx context.Context, _ LostFocusParams) (Raw, error) {
	return a.post(ctx, "lostFocus", "profile", "/api/social/profile/changefgtobg", map[string]any{})
}

// ScanURLParams are the arguments of scanURL.
type ScanURLParams struct {
	URL string `json:"url"`
}

// ScanURL ports zca-js auth.scanURL.
// POST {file}/api/message/scanurl
func (a *API) ScanURL(ctx context.Context, p ScanURLParams) (Raw, error) {
	return a.post(ctx, "scanURL", "file", "/api/message/scanurl", map[string]any{"url": p.URL})
}

// UpdateActiveStatusParams are the arguments of updateActiveStatus.
type UpdateActiveStatusParams struct {
	Active bool `json:"active"`
}

// UpdateActiveStatus ports zca-js auth.updateActiveStatus.
// GET {profile}/api/social/profile/ping (active) or .../deactive (inactive)
func (a *API) UpdateActiveStatus(ctx context.Context, p UpdateActiveStatusParams) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	status, path := 0, "/api/social/profile/deactive"
	if p.Active {
		status, path = 1, "/api/social/profile/ping"
	}
	return a.get(ctx, "updateActiveStatus", "profile", path, map[string]any{
		"status": status,
		"imei":   a.sess.IMEI,
	})
}

// UpdateLangParams are the arguments of updateLang.
type UpdateLangParams struct {
	Language string `json:"language"` // "VI" (default) or "EN"
}

// UpdateLang ports zca-js auth.updateLang.
// GET {profile}/api/social/profile/updatelang
func (a *API) UpdateLang(ctx context.Context, p UpdateLangParams) (Raw, error) {
	lang := p.Language
	if lang == "" {
		lang = "VI"
	}
	return a.get(ctx, "updateLang", "profile", "/api/social/profile/updatelang", map[string]any{"language": lang})
}

// ErrIdentityAmbiguous is returned by VerifiedGlobalID when a uid's globalId
// does not decode back to the same uid on this account.
var ErrIdentityAmbiguous = errors.New("zalo_personal: globalId does not round-trip to the same uid")

// VerifiedGlobalID returns the globalId of uid, the identifier of a Zalo
// account that stays the same whichever account looks at it (a uid is only
// valid for the logged-in account). It is the reverse of ResolveIdentity and
// applies the same two-way check: the profile of uid yields a globalId, and
// that globalId must decode back to uid on this account.
// POST {profile}/api/social/friend/getprofiles/v2, then POST {profile}/api/gid/decrypt
//
// Returns ("", nil) when the profile carries no globalId, and
// ErrIdentityAmbiguous when the round trip lands on a different uid.
func (a *API) VerifiedGlobalID(ctx context.Context, uid string) (string, error) {
	if a == nil || a.sess == nil {
		return "", fmt.Errorf("zalo_personal: API has no session")
	}
	uid = normalizeUserID(uid)
	if uid == "" {
		return "", fmt.Errorf("zalo_personal: verifiedGlobalID: missing uid")
	}
	raw, err := a.post(ctx, "verifiedGlobalID", "profile", "/api/social/friend/getprofiles/v2", map[string]any{
		"friend_pversion_map": []string{authVersionedID(uid)},
		"avatar_size":         120,
		"language":            a.sess.Language,
		"show_online_status":  1,
		"imei":                a.sess.IMEI,
	})
	if err != nil {
		return "", err
	}
	gid := authTruthy(authPickProfile(raw, uid)["globalId"])
	if gid == "" {
		return "", nil
	}
	back, err := a.authDecodeOne(ctx, gid)
	if err != nil {
		return "", err
	}
	if back != uid {
		return "", ErrIdentityAmbiguous
	}
	return gid, nil
}
