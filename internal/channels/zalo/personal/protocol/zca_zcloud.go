package protocol

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Port of the zca-js "zcloud" domain (softty only, no fork counterpart).
//
// Apart from the two viewer-key endpoints, these calls do NOT use the normal
// session `params` encryption. They go through softty's ZCloud client
// (core/zcloud-client.js): the request carries a `cloud-viewer-key` (or
// `zfamily-viewer-key`) header, and both the request `params` and the
// response `data` are AES-256-CBC with the viewer key's `enk` and a random
// 16-byte IV prepended to the ciphertext (crypto/zcloud-cipher.js, Zalo
// module "98yS"). The viewer key pair comes from getCloudViewerKey /
// getFamilyViewerKey and is cached for 15 minutes per session.

func init() {
	register("ackCloudOnboarding", "zcloud", (*API).AckCloudOnboarding)
	register("getCloudDownloadUrls", "zcloud", (*API).GetCloudDownloadUrls)
	register("getCloudInfo", "zcloud", (*API).GetCloudInfo)
	register("getCloudSettings", "zcloud", (*API).GetCloudSettings)
	register("getCloudUploadUrl", "zcloud", (*API).GetCloudUploadUrl)
	register("getCloudViewerKey", "zcloud", (*API).GetCloudViewerKey)
	register("getFamilyProfile", "zcloud", (*API).GetFamilyProfile)
	register("getFamilyUsage", "zcloud", (*API).GetFamilyUsage)
	register("getFamilyViewerKey", "zcloud", (*API).GetFamilyViewerKey)
	register("getUsageMyCloud", "zcloud", (*API).GetUsageMyCloud)
	register("getUsageZCloud", "zcloud", (*API).GetUsageZCloud)
	register("migrateCloudRecent", "zcloud", (*API).MigrateCloudRecent)
	register("resetCloudQueue", "zcloud", (*API).ResetCloudQueue)
	register("submitCloudMediaExtInfo", "zcloud", (*API).SubmitCloudMediaExtInfo)
	register("submitCloudVerifyAction", "zcloud", (*API).SubmitCloudVerifyAction)
	register("verifyCloudMedia", "zcloud", (*API).VerifyCloudMedia)
}

// Absolute bases the JS hard-codes. Variables so tests can redirect them.
var (
	zcloudWPABase         = "https://wpa.chat.zalo.me"  // ZALO_DOMAINS.WPA_CHAT
	zcloudFallbackBase    = "https://zcld.chat.zalo.me" // ZALO_DOMAINS.ZCLOUD_FALLBACK
	zfamilyFallbackBase   = "https://zfml.chat.zalo.me" // ZALO_DOMAINS.ZFAMILY_FALLBACK
	zcloudViewerKeyTTL    = 15 * time.Minute            // ZALO_DEFAULTS.ZCLOUD.VIEWER_KEY_CACHE_TTL_MS
	zcloudViewerKeyCache  sync.Map                      // *Session -> zcloudCachedKey (ctx.zcloudViewerKeyCache)
	zfamilyViewerKeyCache sync.Map                      // *Session -> zcloudCachedKey (ctx.zfamilyViewerKeyCache)
)

const zcloudIVLen = 16 // ZALO_PROTOCOL.ZCLOUD_IV_BYTE_LENGTH

// ZCloudViewerKey is the {viewer_key, enk} pair returned by
// getCloudViewerKey / getFamilyViewerKey. Passing one to a call bypasses the
// cache and disables the refresh-and-retry, as in the JS.
type ZCloudViewerKey struct {
	ViewerKey string `json:"viewer_key"`
	Enk       string `json:"enk"` // base64 AES-256 key
}

type zcloudCachedKey struct {
	key       ZCloudViewerKey
	expiresAt time.Time
}

// zcloudStringList is a JSON array of strings that also accepts one bare string.
type zcloudStringList []string

func (l *zcloudStringList) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*l = zcloudStringList{s}
		return nil
	}
	var v []string
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*l = v
	return nil
}

// --- cipher (port of crypto/zcloud-cipher.js) ---

// zcloudDecodeBase64 is as lenient as Node's Buffer.from(s, "base64"):
// standard or URL alphabet, with or without padding.
func zcloudDecodeBase64(s string) ([]byte, error) {
	s = strings.TrimRight(strings.Join(strings.Fields(s), ""), "=")
	s = strings.NewReplacer("-", "+", "_", "/").Replace(s)
	return base64.RawStdEncoding.DecodeString(s)
}

func zcloudCipherBlock(base64Key string) (cipher.Block, error) {
	key, err := zcloudDecodeBase64(base64Key)
	if err != nil {
		return nil, fmt.Errorf("zcloud key is not valid base64: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("zcloud key must be 32 bytes, got %d", len(key))
	}
	return aes.NewCipher(key)
}

// encryptZCloudAES ports encryptZCloudAES: AES-256-CBC, PKCS#7, random
// 16-byte IV prepended, standard base64.
func encryptZCloudAES(plainText, base64Key string) (string, error) {
	iv := make([]byte, zcloudIVLen)
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return "", err
	}
	return encryptZCloudAESWithIV(plainText, base64Key, iv)
}

func encryptZCloudAESWithIV(plainText, base64Key string, iv []byte) (string, error) {
	block, err := zcloudCipherBlock(base64Key)
	if err != nil {
		return "", err
	}
	if len(iv) != zcloudIVLen {
		return "", fmt.Errorf("zcloud IV must be %d bytes", zcloudIVLen)
	}
	padded, err := pkcs7Pad([]byte(plainText), aes.BlockSize)
	if err != nil {
		return "", err
	}
	out := make([]byte, zcloudIVLen+len(padded))
	copy(out, iv)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out[zcloudIVLen:], padded)
	return base64.StdEncoding.EncodeToString(out), nil
}

// decryptZCloudAES ports decryptZCloudAES: the first 16 bytes are the IV,
// the rest PKCS#7-padded AES-256-CBC ciphertext.
func decryptZCloudAES(base64CipherText, base64Key string) ([]byte, error) {
	block, err := zcloudCipherBlock(base64Key)
	if err != nil {
		return nil, err
	}
	raw, err := zcloudDecodeBase64(base64CipherText)
	if err != nil {
		return nil, fmt.Errorf("zcloud ciphertext is not valid base64: %w", err)
	}
	if len(raw) < zcloudIVLen+aes.BlockSize || (len(raw)-zcloudIVLen)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("zcloud ciphertext has invalid length %d", len(raw))
	}
	plain := make([]byte, len(raw)-zcloudIVLen)
	cipher.NewCBCDecrypter(block, raw[:zcloudIVLen]).CryptBlocks(plain, raw[zcloudIVLen:])
	return pkcs7Unpad(plain, aes.BlockSize)
}

// --- viewer keys ---

// viewerKey fetches (or serves from cache) a viewer key pair. It returns the
// raw response as well, because the JS hands back whatever the server sent.
func (a *API) viewerKey(ctx context.Context, op, path string, cache *sync.Map, force bool) (ZCloudViewerKey, Raw, error) {
	if a == nil || a.sess == nil {
		return ZCloudViewerKey{}, nil, fmt.Errorf("zalo_personal: API has no session")
	}
	if !force {
		if v, ok := cache.Load(a.sess); ok {
			if c := v.(zcloudCachedKey); c.expiresAt.After(time.Now()) {
				raw, err := json.Marshal(c.key)
				return c.key, raw, err
			}
		}
	}
	now := time.Now()
	raw, err := a.do(ctx, req{Op: op, BaseURL: zcloudWPABase, Path: path, Method: http.MethodGet, NoParams: true})
	if err != nil {
		return ZCloudViewerKey{}, nil, err
	}
	// The data may be a JSON object or a string holding JSON.
	if t := bytes.TrimSpace(raw); len(t) > 0 && t[0] == '"' {
		var s string
		if err := json.Unmarshal(t, &s); err != nil || !json.Valid([]byte(s)) {
			return ZCloudViewerKey{}, nil, fmt.Errorf("zalo_personal: %s: failed to parse viewer key response", op)
		}
		raw = Raw(s)
	}
	var key ZCloudViewerKey
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &key)
	}
	if key.ViewerKey != "" && key.Enk != "" {
		cache.Store(a.sess, zcloudCachedKey{key: key, expiresAt: now.Add(zcloudViewerKeyTTL)})
	}
	return key, raw, nil
}

// GetCloudViewerKeyParams are the arguments of getCloudViewerKey.
type GetCloudViewerKeyParams struct {
	ForceRefresh bool `json:"forceRefresh"` // skip the 15-minute cache
}

// GetCloudViewerKey ports zca-js zcloud.getCloudViewerKey.
// GET https://wpa.chat.zalo.me/api/getCloudViewerKey (Zalo PC cmd 12741)
// Normal session encryption, no params. Returns {viewer_key, enk}; cached
// 15 minutes per session.
func (a *API) GetCloudViewerKey(ctx context.Context, p GetCloudViewerKeyParams) (Raw, error) {
	_, raw, err := a.viewerKey(ctx, "getCloudViewerKey", "/api/getCloudViewerKey", &zcloudViewerKeyCache, p.ForceRefresh)
	return raw, err
}

// GetFamilyViewerKeyParams are the arguments of getFamilyViewerKey.
type GetFamilyViewerKeyParams struct {
	ForceRefresh bool `json:"forceRefresh"` // skip the 15-minute cache
}

// GetFamilyViewerKey ports zca-js zcloud.getFamilyViewerKey.
// GET https://wpa.chat.zalo.me/api/getFamilyViewerKey (Zalo PC cmd 12759)
// Normal session encryption, no params. Returns {viewer_key, enk}; cached
// 15 minutes per session.
func (a *API) GetFamilyViewerKey(ctx context.Context, p GetFamilyViewerKeyParams) (Raw, error) {
	_, raw, err := a.viewerKey(ctx, "getFamilyViewerKey", "/api/getFamilyViewerKey", &zfamilyViewerKeyCache, p.ForceRefresh)
	return raw, err
}

// --- ZCloud / ZFamily request flow (port of core/zcloud-client.js) ---

type zcloudReq struct {
	Op         string
	Path       string
	Method     string           // default GET
	Payload    any              // nil = no `params`; otherwise JSON-encoded and ZCloud-encrypted
	Key        *ZCloudViewerKey // caller-supplied key: no cache, no retry
	AllowEmpty bool             // allowEmptyDataOn904: empty data resolves to {}
	Family     bool             // ZFamily flavour: zfamily service, zfamily-viewer-key header, never any params
}

type zcloudEnvelope struct {
	ErrorCode    int             `json:"error_code"`
	ErrorMessage string          `json:"error_message"`
	Data         json.RawMessage `json:"data"`
}

// dataString returns the encrypted data, or "" when it is absent/empty (JS `!json.data`).
func (e zcloudEnvelope) dataString() string {
	var s string
	if json.Unmarshal(e.Data, &s) != nil {
		return ""
	}
	return s
}

func (a *API) zcloudOnce(ctx context.Context, r zcloudReq, key ZCloudViewerKey) (zcloudEnvelope, error) {
	var env zcloudEnvelope
	if key.ViewerKey == "" || key.Enk == "" {
		if r.Family {
			return env, fmt.Errorf("zalo_personal: %s: invalid FamilyViewerKey", r.Op)
		}
		return env, fmt.Errorf("zalo_personal: %s: invalid CloudViewerKey", r.Op)
	}
	service, fallback, header := "zcloud", zcloudFallbackBase, "cloud-viewer-key"
	if r.Family {
		service, fallback, header = "zfamily", zfamilyFallbackBase, "zfamily-viewer-key"
	}
	base := getServiceURL(a.sess, service)
	if base == "" {
		base = fallback
	}
	method := r.Method
	if method == "" {
		method = http.MethodGet
	}
	query := map[string]any{}
	var body io.Reader
	if r.Payload != nil && !r.Family {
		blob, err := json.Marshal(r.Payload)
		if err != nil {
			return env, fmt.Errorf("zalo_personal: %s: encode payload: %w", r.Op, err)
		}
		enc, err := encryptZCloudAES(string(blob), key.Enk)
		if err != nil {
			return env, fmt.Errorf("zalo_personal: %s: encrypt payload: %w", r.Op, err)
		}
		if method == http.MethodPost {
			body = buildFormBody(map[string]string{"params": enc})
		} else {
			query["params"] = enc
		}
	}
	hr, err := http.NewRequestWithContext(ctx, method, makeURL(a.sess, base+r.Path, query, true), body)
	if err != nil {
		return env, err
	}
	setDefaultHeaders(hr, a.sess)
	hr.Header.Set(header, key.ViewerKey)
	resp, err := a.sess.Client.Do(hr)
	if err != nil {
		return env, fmt.Errorf("zalo_personal: %s: %w", r.Op, err)
	}
	defer resp.Body.Close()
	if err := readJSON(resp, &env); err != nil {
		return env, fmt.Errorf("zalo_personal: parse %s response (HTTP %d): %w", r.Op, resp.StatusCode, err)
	}
	return env, nil
}

// zcloudDo ports requestZCloudDecrypted / requestZFamilyDecrypted: use the
// cached viewer key, retry once with a fresh key when the server rejects it
// (any error_code other than 0 and -904), then decrypt `data`.
func (a *API) zcloudDo(ctx context.Context, r zcloudReq) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	fetch := func(force bool) (ZCloudViewerKey, error) {
		if r.Family {
			k, _, err := a.viewerKey(ctx, "getFamilyViewerKey", "/api/getFamilyViewerKey", &zfamilyViewerKeyCache, force)
			return k, err
		}
		k, _, err := a.viewerKey(ctx, "getCloudViewerKey", "/api/getCloudViewerKey", &zcloudViewerKeyCache, force)
		return k, err
	}
	var (
		key ZCloudViewerKey
		err error
	)
	if r.Key != nil {
		key = *r.Key
	} else if key, err = fetch(false); err != nil {
		return nil, err
	}
	env, err := a.zcloudOnce(ctx, r, key)
	if err != nil {
		return nil, err
	}
	if r.Key == nil && env.ErrorCode != 0 && env.ErrorCode != -904 {
		if key, err = fetch(true); err != nil {
			return nil, err
		}
		if env, err = a.zcloudOnce(ctx, r, key); err != nil {
			return nil, err
		}
	}
	if env.ErrorCode != 0 && env.ErrorCode != -904 {
		msg := env.ErrorMessage
		if msg == "" {
			msg = "ZCloud request failed"
			if r.Family {
				msg = "ZFamily request failed"
			}
		}
		return nil, &APIError{Op: r.Op, Code: env.ErrorCode, Message: msg}
	}
	data := env.dataString()
	if data == "" {
		if r.AllowEmpty {
			return Raw("{}"), nil
		}
		return nil, fmt.Errorf("zalo_personal: %s: empty response data (error code %d)", r.Op, env.ErrorCode)
	}
	plain, err := decryptZCloudAES(data, key.Enk)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: decrypt %s response: %w", r.Op, err)
	}
	if !json.Valid(plain) {
		return nil, fmt.Errorf("zalo_personal: %s: decrypted response is not JSON", r.Op)
	}
	return Raw(plain), nil
}

// --- APIs ---

// AckCloudOnboardingParams are the arguments of ackCloudOnboarding.
type AckCloudOnboardingParams struct {
	Payload       map[string]any   `json:"payload"` // default {}
	ViewerKeyInfo *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// AckCloudOnboarding ports zca-js zcloud.ackCloudOnboarding.
// POST {zcloud}/cloudmedia/onboarding/pc/ack/v1 (Zalo PC cmd 12746)
// ZCloud encryption. Empty data resolves to {}.
func (a *API) AckCloudOnboarding(ctx context.Context, p AckCloudOnboardingParams) (Raw, error) {
	payload := p.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	return a.zcloudDo(ctx, zcloudReq{Op: "ackCloudOnboarding", Path: "/cloudmedia/onboarding/pc/ack/v1",
		Method: http.MethodPost, Payload: payload, Key: p.ViewerKeyInfo, AllowEmpty: true})
}

// GetCloudDownloadUrlsParams are the arguments of getCloudDownloadUrls.
// ListNoiseIds takes a []string (in JSON: an array or one bare string).
type GetCloudDownloadUrlsParams struct {
	ListNoiseIds  zcloudStringList `json:"listNoiseIds"`
	ViewerKeyInfo *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// GetCloudDownloadUrls ports zca-js zcloud.getCloudDownloadUrls.
// GET {zcloud}/cloudmedia/downloadurls/pc/v1 (Zalo PC cmd 12743)
// ZCloud encryption.
func (a *API) GetCloudDownloadUrls(ctx context.Context, p GetCloudDownloadUrlsParams) (Raw, error) {
	ids := []string(p.ListNoiseIds)
	if ids == nil {
		ids = []string{}
	}
	return a.zcloudDo(ctx, zcloudReq{Op: "getCloudDownloadUrls", Path: "/cloudmedia/downloadurls/pc/v1",
		Payload: map[string]any{"list_noise_ids": ids}, Key: p.ViewerKeyInfo})
}

// GetCloudInfoParams are the arguments of getCloudInfo.
type GetCloudInfoParams struct {
	ViewerKeyInfo *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// GetCloudInfo ports zca-js zcloud.getCloudInfo.
// GET {zcloud}/zalocloud/cloudinfopcweb/v1/info (Zalo PC cmd 12754)
// ZCloud encryption, no params. Empty data resolves to {}.
func (a *API) GetCloudInfo(ctx context.Context, p GetCloudInfoParams) (Raw, error) {
	return a.zcloudDo(ctx, zcloudReq{Op: "getCloudInfo", Path: "/zalocloud/cloudinfopcweb/v1/info",
		Key: p.ViewerKeyInfo, AllowEmpty: true})
}

// GetCloudSettingsParams are the arguments of getCloudSettings.
type GetCloudSettingsParams struct {
	ViewerKeyInfo *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// GetCloudSettings ports zca-js zcloud.getCloudSettings.
// GET {zcloud}/cloudmedia/info/pc/v1/cloud-settings (Zalo PC cmd 12756)
// ZCloud encryption, no params.
func (a *API) GetCloudSettings(ctx context.Context, p GetCloudSettingsParams) (Raw, error) {
	return a.zcloudDo(ctx, zcloudReq{Op: "getCloudSettings", Path: "/cloudmedia/info/pc/v1/cloud-settings",
		Key: p.ViewerKeyInfo})
}

// GetCloudUploadUrlParams are the arguments of getCloudUploadUrl.
type GetCloudUploadUrlParams struct {
	NumberOfFiles *int             `json:"numberOfFiles"` // default 1
	ViewerKeyInfo *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// GetCloudUploadUrl ports zca-js zcloud.getCloudUploadUrl.
// GET {zcloud}/zalocloud/migration/v1/getuploadurl (Zalo PC cmd 12752)
// ZCloud encryption.
func (a *API) GetCloudUploadUrl(ctx context.Context, p GetCloudUploadUrlParams) (Raw, error) {
	n := 1
	if p.NumberOfFiles != nil {
		n = *p.NumberOfFiles
	}
	return a.zcloudDo(ctx, zcloudReq{Op: "getCloudUploadUrl", Path: "/zalocloud/migration/v1/getuploadurl",
		Payload: map[string]any{"number_of_files": n}, Key: p.ViewerKeyInfo})
}

// GetFamilyProfileParams are the arguments of getFamilyProfile.
type GetFamilyProfileParams struct {
	FamilyKeyInfo *ZCloudViewerKey `json:"familyKeyInfo"` // from getFamilyViewerKey
}

// GetFamilyProfile ports zca-js zcloud.getFamilyProfile.
// GET {zfamily}/zfamily/pc/family-profile/v1/family (Zalo PC cmd 12757)
// ZFamily flavour: `zfamily-viewer-key` header, key from getFamilyViewerKey,
// no params. Empty data resolves to {}.
func (a *API) GetFamilyProfile(ctx context.Context, p GetFamilyProfileParams) (Raw, error) {
	return a.zcloudDo(ctx, zcloudReq{Op: "getFamilyProfile", Path: "/zfamily/pc/family-profile/v1/family",
		Key: p.FamilyKeyInfo, AllowEmpty: true, Family: true})
}

// GetFamilyUsageParams are the arguments of getFamilyUsage.
type GetFamilyUsageParams struct {
	ViewerKeyInfo *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// GetFamilyUsage ports zca-js zcloud.getFamilyUsage.
// GET {zcloud}/cloudmedia/info/pc/v1/family-usage (Zalo PC cmd 12758)
// ZCloud encryption (cloud viewer key, not the family one), no params.
func (a *API) GetFamilyUsage(ctx context.Context, p GetFamilyUsageParams) (Raw, error) {
	return a.zcloudDo(ctx, zcloudReq{Op: "getFamilyUsage", Path: "/cloudmedia/info/pc/v1/family-usage",
		Key: p.ViewerKeyInfo})
}

// GetUsageMyCloudParams are the arguments of getUsageMyCloud.
type GetUsageMyCloudParams struct {
	ViewerKeyInfo *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// GetUsageMyCloud ports zca-js zcloud.getUsageMyCloud.
// GET {zcloud}/cloudmedia/info/pc/v1/usage-mycloud (Zalo PC cmd 12748)
// ZCloud encryption, no params.
func (a *API) GetUsageMyCloud(ctx context.Context, p GetUsageMyCloudParams) (Raw, error) {
	return a.zcloudDo(ctx, zcloudReq{Op: "getUsageMyCloud", Path: "/cloudmedia/info/pc/v1/usage-mycloud",
		Key: p.ViewerKeyInfo})
}

// GetUsageZCloudParams are the arguments of getUsageZCloud.
type GetUsageZCloudParams struct {
	ViewerKeyInfo *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// GetUsageZCloud ports zca-js zcloud.getUsageZCloud.
// GET {zcloud}/cloudmedia/info/pc/v2/usage (Zalo PC cmd 12749)
// ZCloud encryption, no params.
func (a *API) GetUsageZCloud(ctx context.Context, p GetUsageZCloudParams) (Raw, error) {
	return a.zcloudDo(ctx, zcloudReq{Op: "getUsageZCloud", Path: "/cloudmedia/info/pc/v2/usage",
		Key: p.ViewerKeyInfo})
}

// MigrateCloudRecentParams are the arguments of migrateCloudRecent.
type MigrateCloudRecentParams struct {
	Payload       map[string]any   `json:"payload"` // nil sends no params, as JS does for undefined
	ViewerKeyInfo *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// MigrateCloudRecent ports zca-js zcloud.migrateCloudRecent.
// POST {zcloud}/zalocloud/migration/v1/migraterecent (Zalo PC cmd 12753)
// ZCloud encryption. The payload is passed through as given.
func (a *API) MigrateCloudRecent(ctx context.Context, p MigrateCloudRecentParams) (Raw, error) {
	return a.zcloudDo(ctx, zcloudReq{Op: "migrateCloudRecent", Path: "/zalocloud/migration/v1/migraterecent",
		Method: http.MethodPost, Payload: zcloudOptionalPayload(p.Payload), Key: p.ViewerKeyInfo})
}

// ResetCloudQueueParams are the arguments of resetCloudQueue.
type ResetCloudQueueParams struct {
	ViewerKeyInfo *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// ResetCloudQueue ports zca-js zcloud.resetCloudQueue.
// GET {zcloud}/cloudmedia/queue/pc/reset (Zalo PC cmd 12744)
// ZCloud encryption, no params. Empty data resolves to {}.
func (a *API) ResetCloudQueue(ctx context.Context, p ResetCloudQueueParams) (Raw, error) {
	return a.zcloudDo(ctx, zcloudReq{Op: "resetCloudQueue", Path: "/cloudmedia/queue/pc/reset",
		Key: p.ViewerKeyInfo, AllowEmpty: true})
}

// SubmitCloudMediaExtInfoParams are the arguments of submitCloudMediaExtInfo.
type SubmitCloudMediaExtInfoParams struct {
	Info          json.RawMessage  `json:"info"` // JSON array of media ext-info items, passed through
	ViewerKeyInfo *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// SubmitCloudMediaExtInfo ports zca-js zcloud.submitCloudMediaExtInfo.
// POST {zcloud}/cloudmedia/queue/pc/submitMediaExtInfo (Zalo PC cmd 12745)
// ZCloud encryption.
func (a *API) SubmitCloudMediaExtInfo(ctx context.Context, p SubmitCloudMediaExtInfoParams) (Raw, error) {
	payload := map[string]any{} // {info: undefined} stringifies to {}
	if len(bytes.TrimSpace(p.Info)) > 0 {
		payload["info"] = p.Info
	}
	return a.zcloudDo(ctx, zcloudReq{Op: "submitCloudMediaExtInfo", Path: "/cloudmedia/queue/pc/submitMediaExtInfo",
		Method: http.MethodPost, Payload: payload, Key: p.ViewerKeyInfo})
}

// SubmitCloudVerifyActionParams are the arguments of submitCloudVerifyAction.
type SubmitCloudVerifyActionParams struct {
	Payload       map[string]any   `json:"payload"` // nil sends no params, as JS does for undefined
	ViewerKeyInfo *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// SubmitCloudVerifyAction ports zca-js zcloud.submitCloudVerifyAction.
// POST {zcloud}/cloudmedia/onboarding/pc/ack/v2 (Zalo PC cmd 12750)
// ZCloud encryption. Empty data resolves to {}.
func (a *API) SubmitCloudVerifyAction(ctx context.Context, p SubmitCloudVerifyActionParams) (Raw, error) {
	return a.zcloudDo(ctx, zcloudReq{Op: "submitCloudVerifyAction", Path: "/cloudmedia/onboarding/pc/ack/v2",
		Method: http.MethodPost, Payload: zcloudOptionalPayload(p.Payload), Key: p.ViewerKeyInfo, AllowEmpty: true})
}

// VerifyCloudMediaParams are the arguments of verifyCloudMedia (the JS
// `options` fields, flattened).
type VerifyCloudMediaParams struct {
	LastNoiseID    string           `json:"lastNoiseId"`    // default ""
	LoadType       int              `json:"loadType"`       // default 0
	ListNoiseIds   []string         `json:"listNoiseIds"`   // default []
	TrackingSource int              `json:"trackingSource"` // default 0
	ViewerKeyInfo  *ZCloudViewerKey `json:"viewerKeyInfo"`
}

// VerifyCloudMedia ports zca-js zcloud.verifyCloudMedia.
// GET {zcloud}/cloudmedia/queue/pc/verify (Zalo PC cmd 12740 / 12761)
// ZCloud encryption.
func (a *API) VerifyCloudMedia(ctx context.Context, p VerifyCloudMediaParams) (Raw, error) {
	ids := p.ListNoiseIds
	if ids == nil {
		ids = []string{}
	}
	return a.zcloudDo(ctx, zcloudReq{Op: "verifyCloudMedia", Path: "/cloudmedia/queue/pc/verify",
		Payload: map[string]any{
			"lastNoiseId":     p.LastNoiseID,
			"loadType":        p.LoadType,
			"listNoiseIds":    ids,
			"tracking_source": p.TrackingSource,
		}, Key: p.ViewerKeyInfo})
}

// zcloudOptionalPayload turns a nil map into an untyped nil so that no
// `params` is sent at all.
func zcloudOptionalPayload(m map[string]any) any {
	if m == nil {
		return nil
	}
	return m
}
