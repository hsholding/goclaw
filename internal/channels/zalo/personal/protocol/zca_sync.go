package protocol

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Port of the zca-js "sync" domain: the legacy phone -> PC message sync
// endpoints. Zalo has retired them server-side (verified 2026-11-02:
// pull_mobile_msg answers with empty data, get_backupmsginfo with HTTP 404).
// They are ported faithfully for completeness only.

func init() {
	register("cancelPullMobile", "sync", (*API).CancelPullMobile)
	register("deleteMobileMsgSnapshot", "sync", (*API).DeleteMobileMsgSnapshot)
	register("downloadTransferSync", "sync", (*API).DownloadTransferSync)
	register("getBackupMsgInfo", "sync", (*API).GetBackupMsgInfo)
	register("getCrossDbInfo", "sync", (*API).GetCrossDbInfo)
	register("getSyncData", "sync", (*API).GetSyncData)
	register("pullMobile", "sync", (*API).PullMobile)
	register("requestSyncFromPhone", "sync", (*API).RequestSyncFromPhone)
	register("submitSyncMediaActions", "sync", (*API).SubmitSyncMediaActions)
	register("uploadBackupChunk", "sync", (*API).UploadBackupChunk)
}

// Absolute bases the JS hard-codes. Variables so tests can redirect them.
var (
	syncTransferBase     = "https://transfersync.zaloapp.com" // ZALO_DOMAINS.TRANSFER_SYNC
	syncBackupFallback   = "https://bkpc2mb.zaloapp.com"      // uploadBackupChunk fallback
	syncChatWebCookieURL = "https://chat.zalo.me/"            // ZALO_DOMAINS.CHAT_WEB + "/"
)

const (
	syncTransferDownloadPath = "/api/transfer-sync-v2/download"
	zdbMagic                 = "ZDB4.0"
	zdbChunkSize             = 0x10000
)

// syncFlexString accepts a JSON string or a JSON number and keeps its text.
type syncFlexString string

func (s *syncFlexString) UnmarshalJSON(b []byte) error {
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
		*s = syncFlexString(v)
		return nil
	}
	*s = syncFlexString(b)
	return nil
}

// syncGet performs a GET on the `file` service with the extra `nretry`
// request HEADER that getBackupMsgInfo / getCrossDbInfo send (the shared
// request helper cannot set headers).
func (a *API) syncGet(ctx context.Context, op, path string, payload map[string]any, nretry int) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	base := getServiceURL(a.sess, "file")
	if base == "" {
		return nil, fmt.Errorf("zalo_personal: no service URL for file")
	}
	query := map[string]any{}
	if payload != nil {
		enc, err := encryptPayload(a.sess, compact(payload))
		if err != nil {
			return nil, fmt.Errorf("zalo_personal: encrypt %s payload: %w", op, err)
		}
		query["params"] = enc
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodGet, makeURL(a.sess, base+path, query, true), nil)
	if err != nil {
		return nil, err
	}
	setDefaultHeaders(hr, a.sess)
	hr.Header.Set("nretry", strconv.Itoa(nretry))
	resp, err := a.sess.Client.Do(hr)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("zalo_personal: %s: request failed with status code %d", op, resp.StatusCode)
	}
	return readAPIResponse(a.sess, resp, op, false)
}

// CancelPullMobileParams are the arguments of cancelPullMobile.
type CancelPullMobileParams struct {
	PublicKey string `json:"public_key"`
	PCName    string `json:"pc_name"` // default "Web"
}

// CancelPullMobile ports zca-js sync.cancelPullMobile.
// GET {file}/api/message/cancel_pull_mobile_msg (Zalo PC cmd 12700)
// Legacy endpoint, reported dead server-side.
func (a *API) CancelPullMobile(ctx context.Context, p CancelPullMobileParams) (Raw, error) {
	if p.PublicKey == "" {
		return nil, fmt.Errorf("zalo_personal: cancelPullMobile: missing public_key")
	}
	if p.PCName == "" {
		p.PCName = "Web"
	}
	return a.do(ctx, req{
		Op: "cancelPullMobile", Service: "file", Path: "/api/message/cancel_pull_mobile_msg", Method: http.MethodGet,
		Payload: map[string]any{"pc_name": p.PCName, "public_key": p.PublicKey, "imei": a.sess.IMEI},
		Query:   map[string]any{"nretry": 0},
	})
}

// DeleteMobileMsgSnapshotParams are the arguments of deleteMobileMsgSnapshot.
type DeleteMobileMsgSnapshotParams struct {
	PublicKey string `json:"publicKey"` // RSA SPKI DER base64 of the sync session
}

// DeleteMobileMsgSnapshot ports zca-js sync.deleteMobileMsgSnapshot.
// GET {file}/api/message/delete_snapshot_mobile_msg (Zalo PC cmd 12003)
// Legacy endpoint, reported dead server-side.
func (a *API) DeleteMobileMsgSnapshot(ctx context.Context, p DeleteMobileMsgSnapshotParams) (Raw, error) {
	if p.PublicKey == "" {
		return nil, fmt.Errorf("zalo_personal: deleteMobileMsgSnapshot: missing publicKey")
	}
	return a.get(ctx, "deleteMobileMsgSnapshot", "file", "/api/message/delete_snapshot_mobile_msg",
		map[string]any{"public_key": p.PublicKey, "imei": a.sess.IMEI})
}

// DownloadTransferSyncParams are the arguments of downloadTransferSync:
// either a full URL, or the {key, exp, sig} triple. When invoked dynamically
// the params may also be a bare JSON string holding the URL, as in JS.
type DownloadTransferSyncParams struct {
	URL string         `json:"url"`
	Key string         `json:"key"`
	Exp syncFlexString `json:"exp"`
	Sig string         `json:"sig"`
}

// UnmarshalJSON accepts either a bare URL string or the object form.
func (p *DownloadTransferSyncParams) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &p.URL)
	}
	type plain DownloadTransferSyncParams
	return json.Unmarshal(b, (*plain)(p))
}

// DownloadTransferSync ports zca-js sync.downloadTransferSync.
// GET https://transfersync.zaloapp.com/api/transfer-sync-v2/download?key=&exp=&sig= (or the given URL)
// Legacy endpoint, reported dead server-side. Plain download, no encryption.
// The JS resolves with a Buffer; here the bytes come back as JSON
// {"size": <n>, "data": "<standard base64>"}.
func (a *API) DownloadTransferSync(ctx context.Context, p DownloadTransferSyncParams) (Raw, error) {
	data, err := a.downloadTransferSyncBytes(ctx, p)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"size": len(data), "data": base64.StdEncoding.EncodeToString(data)})
}

func (a *API) downloadTransferSyncBytes(ctx context.Context, p DownloadTransferSyncParams) ([]byte, error) {
	const op = "downloadTransferSync"
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	var target string
	if p.URL != "" {
		u, err := url.Parse(p.URL)
		if err != nil {
			return nil, fmt.Errorf("zalo_personal: %s: invalid URL", op)
		}
		if u.Scheme != "https" && u.Scheme != "http" {
			return nil, fmt.Errorf("zalo_personal: %s: unsupported protocol in URL: %s:", op, u.Scheme)
		}
		if h := u.Hostname(); h == "169.254.169.254" || h == "metadata.google.internal" {
			return nil, fmt.Errorf("zalo_personal: %s: blocked internal metadata hostname in URL", op)
		}
		target = p.URL
	} else {
		if p.Key == "" || p.Exp == "" || p.Sig == "" {
			return nil, fmt.Errorf("zalo_personal: %s: missing key, exp or sig", op)
		}
		qs := url.Values{}
		qs.Set("key", p.Key)
		qs.Set("exp", string(p.Exp))
		qs.Set("sig", p.Sig)
		target = syncTransferBase + syncTransferDownloadPath + "?" + qs.Encode()
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	setDefaultHeaders(hr, a.sess)
	hr.Header.Del("Accept-Encoding") // binary body: let net/http negotiate and decode gzip itself
	resp, err := a.sess.Client.Do(hr)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("zalo_personal: %s: failed to download transfer snapshot: %s", op, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

// GetBackupMsgInfoParams are the arguments of getBackupMsgInfo.
type GetBackupMsgInfoParams struct {
	Nretry int `json:"nretry"` // sent as a request header, default 0
}

// GetBackupMsgInfo ports zca-js sync.getBackupMsgInfo.
// GET {file}/api/message/get_backupmsginfo (Zalo PC cmd 12096)
// Legacy endpoint, reported dead server-side (HTTP 404). No encrypted
// params; `nretry` travels as a request header.
func (a *API) GetBackupMsgInfo(ctx context.Context, p GetBackupMsgInfoParams) (Raw, error) {
	return a.syncGet(ctx, "getBackupMsgInfo", "/api/message/get_backupmsginfo", nil, p.Nretry)
}

// GetCrossDbInfoParams are the arguments of getCrossDbInfo.
type GetCrossDbInfoParams struct {
	PCName      string `json:"pcName"`      // default "Web"
	SyncSession string `json:"syncSession"` // default ""
	Nretry      int    `json:"nretry"`      // sent as a request header, default 0
}

// GetCrossDbInfo ports zca-js sync.getCrossDbInfo.
// GET {file}/api/message/get_crossdb (Zalo PC cmd 12412)
// Legacy endpoint, reported dead server-side. `nretry` travels as a request header.
func (a *API) GetCrossDbInfo(ctx context.Context, p GetCrossDbInfoParams) (Raw, error) {
	if p.PCName == "" {
		p.PCName = "Web"
	}
	return a.syncGet(ctx, "getCrossDbInfo", "/api/message/get_crossdb",
		map[string]any{"pc_name": p.PCName, "sync_session": p.SyncSession}, p.Nretry)
}

// GetSyncDataParams are the arguments of getSyncData (the fields of a
// `syncmsg_info` sync event plus the output options).
type GetSyncDataParams struct {
	URL            string `json:"url"`
	EncryptedKey   string `json:"encrypted_key"`
	FileName       string `json:"file_name"`
	FileSize       int64  `json:"file_size"`
	ChecksumCode   string `json:"checksum_code"`
	FromSeqID      int64  `json:"from_seq_id"`
	IsFullTransfer int    `json:"is_full_transfer"`
	ReturnStream   bool   `json:"returnStream"`
	SavePath       string `json:"savePath"` // default "./"

	// PrivateKey is a Go-port extension (not in zca-js): the RSA private key
	// of the sync session (PKCS#8/PKCS#1 PEM, or the bare base64 DER that
	// requestSyncFromPhone returns as privateKeyBase64). When set and
	// ReturnStream is false, the downloaded file is also decrypted with the
	// port of zca-js crypto/zdb-cipher.js and the plaintext ZDB4.0 container
	// is written next to it as "<name>.zdb"; its table of contents is
	// returned under data.decrypted.
	PrivateKey string `json:"privateKey"`
}

// GetSyncData ports zca-js sync.getSyncData.
// GET <url from the syncmsg_info event> (plain download of a ".db.crypt" ZDB4.0 file)
// Legacy endpoint, reported dead server-side.
//
// Like the JS, the result is {"success":true,"data":{file_path,encrypted_key,metadata}}
// after the file is written under savePath. On failure the JS resolves with
// {"success":false,"error":...}; this port returns that same JSON AND a Go error.
// With returnStream the JS hands back the live response stream; a stream
// cannot cross the JSON boundary, so here nothing is written to disk and the
// body is returned as base64 in stream.data next to the same metadata and
// response fields. Accept-Encoding is left to net/http (the JS asks for
// "gzip, deflate, br" and lets fetch decode it).
func (a *API) GetSyncData(ctx context.Context, p GetSyncDataParams) (Raw, error) {
	out, err := a.getSyncData(ctx, p)
	if err != nil {
		raw, _ := json.Marshal(map[string]any{"success": false, "error": err.Error()})
		return raw, err
	}
	return json.Marshal(out)
}

func (a *API) getSyncData(ctx context.Context, p GetSyncDataParams) (map[string]any, error) {
	const op = "getSyncData"
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	if p.URL == "" {
		return nil, fmt.Errorf("zalo_personal: %s: missing url", op)
	}
	if !p.ReturnStream && p.FileName == "" {
		return nil, fmt.Errorf("zalo_personal: %s: missing file_name", op)
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, nil)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
	}
	// The JS sends exactly these headers (raw request, no defaults) and the
	// chat.zalo.me cookies regardless of the download host.
	hr.Header.Set("Cache-Control", "no-store, must-revalidate")
	hr.Header.Set("Pragma", "no-cache")
	hr.Header.Set("Accept-Language", "en-US")
	hr.Header.Set("User-Agent", a.sess.UserAgent)
	hr.Header.Set("Expires", "0")
	hr.Header.Set("Sec-Fetch-Dest", "empty")
	hr.Header.Set("Sec-Fetch-Mode", "no-cors")
	hr.Header.Set("Sec-Fetch-Site", "none")
	hr.Header.Set("Connection", "keep-alive")
	if a.sess.CookieJar != nil {
		if cu, err := url.Parse(syncChatWebCookieURL); err == nil {
			var parts []string
			for _, c := range a.sess.CookieJar.Cookies(cu) {
				parts = append(parts, c.Name+"="+c.Value)
			}
			if len(parts) > 0 {
				hr.Header.Set("Cookie", strings.Join(parts, "; "))
			}
		}
	}
	client := &http.Client{}
	if a.sess.Client != nil {
		c := *a.sess.Client
		c.Jar = nil // cookies are set by hand above
		client = &c
	}
	resp, err := client.Do(hr)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("zalo_personal: %s: failed to download sync file: HTTP %d", op, resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
	}

	if p.ReturnStream {
		return map[string]any{
			"success": true,
			"stream": map[string]any{
				"data": base64.StdEncoding.EncodeToString(body),
				"metadata": map[string]any{
					"file_name":        p.FileName,
					"file_size":        p.FileSize,
					"checksum_code":    p.ChecksumCode,
					"from_seq_id":      p.FromSeqID,
					"is_full_transfer": p.IsFullTransfer,
					"encrypted_key":    p.EncryptedKey,
				},
				"response": map[string]any{
					"status":        resp.StatusCode,
					"statusText":    http.StatusText(resp.StatusCode),
					"url":           resp.Request.URL.String(),
					"contentType":   resp.Header.Get("Content-Type"),
					"contentLength": resp.Header.Get("Content-Length"),
				},
			},
		}, nil
	}

	fileName := p.FileName
	if !strings.HasSuffix(fileName, ".db.crypt") {
		fileName += ".db.crypt"
	}
	savePath := p.SavePath
	if savePath == "" {
		savePath = "./"
	}
	fullPath := filepath.Join(savePath, fileName)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
	}
	if err := os.WriteFile(fullPath, body, 0o600); err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
	}
	data := map[string]any{
		"file_path":     fullPath,
		"encrypted_key": p.EncryptedKey,
		"metadata": map[string]any{
			"file_name":        fileName,
			"file_size":        p.FileSize,
			"checksum_code":    p.ChecksumCode,
			"from_seq_id":      p.FromSeqID,
			"is_full_transfer": p.IsFullTransfer,
		},
	}

	if p.PrivateKey != "" {
		plain, err := DecryptZDB(p.PrivateKey, p.EncryptedKey, body)
		if err != nil {
			return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
		}
		entries, xzOffset, err := ParseZDBHeader(plain)
		if err != nil {
			return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
		}
		plainPath := strings.TrimSuffix(fullPath, ".db.crypt") + ".zdb"
		if err := os.WriteFile(plainPath, plain, 0o600); err != nil {
			return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
		}
		data["decrypted"] = map[string]any{"file_path": plainPath, "entries": entries, "xz_offset": xzOffset}
	}
	return map[string]any{"success": true, "data": data}, nil
}

// PullMobileParams are the arguments of pullMobile.
type PullMobileParams struct {
	PublicKey string `json:"public_key"` // RSA SPKI DER base64
	PCName    string `json:"pc_name"`    // default "Web"
	FromSeqID int64  `json:"from_seq_id"`
	IsRetry   int    `json:"is_retry"`
	MinSeqID  int64  `json:"min_seq_id"`
	TempKey   string `json:"temp_key"`
}

// PullMobile ports zca-js sync.pullMobile.
// GET {file}/api/message/pull_mobile_msg (Zalo PC cmd 12000)
// Legacy endpoint, reported dead server-side (answers with empty data; no
// sync_event follows).
func (a *API) PullMobile(ctx context.Context, p PullMobileParams) (Raw, error) {
	if p.PublicKey == "" {
		return nil, fmt.Errorf("zalo_personal: pullMobile: missing public_key")
	}
	if p.PCName == "" {
		p.PCName = "Web"
	}
	return a.do(ctx, req{
		Op: "pullMobile", Service: "file", Path: "/api/message/pull_mobile_msg", Method: http.MethodGet,
		Payload: map[string]any{
			"pc_name":     p.PCName,
			"public_key":  p.PublicKey,
			"from_seq_id": p.FromSeqID,
			"is_retry":    p.IsRetry,
			"min_seq_id":  p.MinSeqID,
			"temp_key":    p.TempKey,
			"imei":        a.sess.IMEI,
		},
		Query: map[string]any{"nretry": 0},
	})
}

// RequestSyncFromPhoneParams are the options of requestSyncFromPhone. A
// caller-managed key pair is used only when both PublicKeyBase64 and
// PrivateKey are set (same rule as the JS); otherwise a fresh RSA-2048 pair
// is generated.
type RequestSyncFromPhoneParams struct {
	PCName           string `json:"pcName"` // default "Web"
	TempKey          string `json:"tempKey"`
	FromSeqID        int64  `json:"fromSeqId"`
	IsRetry          int    `json:"isRetry"`
	MinSeqID         int64  `json:"minSeqId"`
	PublicKeyBase64  string `json:"publicKeyBase64"`
	PrivateKeyBase64 string `json:"privateKeyBase64"`
	PublicKey        string `json:"publicKey"`
	PrivateKey       string `json:"privateKey"`
}

// RequestSyncFromPhone ports zca-js sync.requestSyncFromPhone.
// GET {file}/api/message/pull_mobile_msg (Zalo PC cmd 12000), via PullMobile
// Legacy endpoint, reported dead server-side.
// Returns {success, pcName, publicKeyBase64, privateKeyBase64, publicKey, privateKey}
// like the JS (keys: SPKI / PKCS#8, PEM and base64 DER).
func (a *API) RequestSyncFromPhone(ctx context.Context, p RequestSyncFromPhoneParams) (Raw, error) {
	var kp rsaSyncKeyPair
	if p.PublicKeyBase64 != "" && p.PrivateKey != "" {
		kp = rsaSyncKeyPair{
			PublicKeyBase64:  p.PublicKeyBase64,
			PrivateKeyBase64: p.PrivateKeyBase64,
			PublicKey:        p.PublicKey,
			PrivateKey:       p.PrivateKey,
		}
		if kp.PublicKey == "" {
			kp.PublicKey = p.PublicKeyBase64
		}
	} else {
		var err error
		if kp, err = generateRSASyncKeyPair(); err != nil {
			return nil, fmt.Errorf("zalo_personal: requestSyncFromPhone: generate RSA key pair: %w", err)
		}
	}
	pcName := p.PCName
	if pcName == "" {
		pcName = "Web"
	}
	if _, err := a.PullMobile(ctx, PullMobileParams{
		PCName: pcName, PublicKey: kp.PublicKeyBase64, FromSeqID: p.FromSeqID,
		IsRetry: p.IsRetry, MinSeqID: p.MinSeqID, TempKey: p.TempKey,
	}); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"success":          true,
		"pcName":           pcName,
		"publicKeyBase64":  kp.PublicKeyBase64,
		"privateKeyBase64": kp.PrivateKeyBase64,
		"publicKey":        kp.PublicKey,
		"privateKey":       kp.PrivateKey,
	})
}

// SubmitSyncMediaActionsParams are the arguments of submitSyncMediaActions.
type SubmitSyncMediaActionsParams struct {
	SyncList json.RawMessage `json:"syncList"` // JSON array, sent stringified
}

// SubmitSyncMediaActions ports zca-js sync.submitSyncMediaActions.
// POST {sync_action}/api/sync_action/media (Zalo PC cmd 16213)
// Legacy endpoint, reported dead server-side.
func (a *API) SubmitSyncMediaActions(ctx context.Context, p SubmitSyncMediaActionsParams) (Raw, error) {
	var syncList any // JSON.stringify(undefined) is undefined: key omitted
	if len(bytes.TrimSpace(p.SyncList)) > 0 {
		syncList = jsonString(p.SyncList)
	}
	return a.post(ctx, "submitSyncMediaActions", "sync_action", "/api/sync_action/media",
		map[string]any{"syncList": syncList, "imei": a.sess.IMEI})
}

// UploadBackupChunkParams are the arguments of uploadBackupChunk. The JS
// takes an opaque FormData / BodyInit and posts it untouched, so the body
// layout is the caller's: with FieldName empty the file bytes are the raw
// request body (ContentType, default application/octet-stream); with
// FieldName set a multipart body is built from Fields plus the file part.
type UploadBackupChunkParams struct {
	FilePath    string            `json:"filePath"`
	FieldName   string            `json:"fieldName"`
	FileName    string            `json:"fileName"` // multipart file name, default base name of FilePath
	ContentType string            `json:"contentType"`
	Fields      map[string]string `json:"fields"`
}

// UploadBackupChunk ports zca-js sync.uploadBackupChunk.
// POST {backuppcmobile | https://bkpc2mb.zaloapp.com}/api/backuppc2mb/upload (Zalo PC cmd 13538)
// Legacy endpoint, reported dead server-side. No encrypted params.
func (a *API) UploadBackupChunk(ctx context.Context, p UploadBackupChunkParams) (Raw, error) {
	const op = "uploadBackupChunk"
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	if p.FilePath == "" {
		return nil, fmt.Errorf("zalo_personal: %s: missing filePath", op)
	}
	data, err := os.ReadFile(p.FilePath)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
	}
	contentType := p.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	var body bytes.Buffer
	if p.FieldName == "" {
		body.Write(data)
	} else {
		w := multipart.NewWriter(&body)
		for k, v := range p.Fields {
			if err := w.WriteField(k, v); err != nil {
				return nil, err
			}
		}
		fileName := p.FileName
		if fileName == "" {
			fileName = filepath.Base(p.FilePath)
		}
		h := make(map[string][]string)
		h["Content-Disposition"] = []string{fmt.Sprintf(`form-data; name=%q; filename=%q`, p.FieldName, fileName)}
		h["Content-Type"] = []string{contentType}
		part, err := w.CreatePart(h)
		if err != nil {
			return nil, err
		}
		if _, err := part.Write(data); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
		contentType = w.FormDataContentType()
	}
	base := getServiceURL(a.sess, "backuppcmobile")
	if base == "" {
		base = syncBackupFallback
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost,
		makeURL(a.sess, base+"/api/backuppc2mb/upload", nil, true), &body)
	if err != nil {
		return nil, err
	}
	setDefaultHeaders(hr, a.sess)
	hr.Header.Set("Content-Type", contentType)
	resp, err := a.sess.Client.Do(hr)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("zalo_personal: %s: request failed with status code %d", op, resp.StatusCode)
	}
	return readAPIResponse(a.sess, resp, op, false)
}

// --- RSA key pair + ZDB4.0 cipher (port of zca-js crypto/zdb-cipher.js) ---

type rsaSyncKeyPair struct {
	PublicKeyBase64  string // SPKI DER, base64
	PrivateKeyBase64 string // PKCS#8 DER, base64
	PublicKey        string // SPKI PEM
	PrivateKey       string // PKCS#8 PEM
}

// generateRSASyncKeyPair ports generateRSAKeyPair: RSA-2048, SPKI public
// key and PKCS#8 private key, each as PEM and as bare base64 DER.
func generateRSASyncKeyPair() (rsaSyncKeyPair, error) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return rsaSyncKeyPair{}, err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return rsaSyncKeyPair{}, err
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return rsaSyncKeyPair{}, err
	}
	return rsaSyncKeyPair{
		PublicKeyBase64:  base64.StdEncoding.EncodeToString(pubDER),
		PrivateKeyBase64: base64.StdEncoding.EncodeToString(privDER),
		PublicKey:        string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})),
		PrivateKey:       string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER})),
	}, nil
}

// parseRSAPrivateKey reads a PKCS#8 or PKCS#1 private key given as PEM
// (literal "\n" sequences tolerated, as in the JS) or as bare base64 DER.
func parseRSAPrivateKey(key string) (*rsa.PrivateKey, error) {
	clean := strings.ReplaceAll(key, `\n`, "\n")
	var der []byte
	if block, _ := pem.Decode([]byte(clean)); block != nil {
		der = block.Bytes
	} else {
		compactKey := strings.Join(strings.Fields(clean), "")
		b, err := base64.StdEncoding.DecodeString(compactKey)
		if err != nil {
			return nil, fmt.Errorf("private key is neither PEM nor base64 DER")
		}
		der = b
	}
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		if rk, ok := k.(*rsa.PrivateKey); ok {
			return rk, nil
		}
		return nil, fmt.Errorf("private key is not an RSA key")
	}
	rk, err := x509.ParsePKCS1PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("cannot parse RSA private key: %w", err)
	}
	return rk, nil
}

// decryptWithPrivateKey ports decryptWithPrivateKey: RSA PKCS#1 v1.5
// decryption of the base64 `encrypted_key` of a syncmsg_info event.
func decryptWithPrivateKey(privateKey, encryptedBase64 string) ([]byte, error) {
	priv, err := parseRSAPrivateKey(privateKey)
	if err != nil {
		return nil, err
	}
	ct, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encryptedBase64))
	if err != nil {
		return nil, fmt.Errorf("encrypted_key is not valid base64: %w", err)
	}
	return rsa.DecryptPKCS1v15(nil, priv, ct)
}

// deriveZdbAESKey ports deriveZdbAesKey: the AES-256 key is the first 32
// uppercase hex characters of the RSA-decrypted bytes, taken as ASCII.
func deriveZdbAESKey(decrypted []byte) ([]byte, error) {
	upperHex := strings.ToUpper(hex.EncodeToString(decrypted))
	if len(upperHex) < 32 {
		return nil, fmt.Errorf("decrypted RSA key hex is too short (%d chars, expected >= 32)", len(upperHex))
	}
	return []byte(upperHex[:32]), nil
}

// decryptZdbBuffer ports decryptZdbBuffer: independent 64KB AES-256-CBC
// chunks with a zero IV and no padding, starting at offset 0 or 4.
func decryptZdbBuffer(buf, aesKey []byte) ([]byte, error) {
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return nil, err
	}
	zeroIV := make([]byte, aes.BlockSize)
	for _, start := range []int{0, 4} {
		encLen := (len(buf) - start) / 16 * 16
		if len(buf) < start || encLen < 16 {
			continue
		}
		first := min(zdbChunkSize, encLen)
		out := make([]byte, encLen)
		cipher.NewCBCDecrypter(block, zeroIV).CryptBlocks(out[:first], buf[start:start+first])
		if !bytes.HasPrefix(out, []byte(zdbMagic)) {
			continue
		}
		for off := zdbChunkSize; off < encLen; off += zdbChunkSize {
			n := min(zdbChunkSize, encLen-off)
			cipher.NewCBCDecrypter(block, zeroIV).CryptBlocks(out[off:off+n], buf[start+off:start+off+n])
		}
		return out, nil
	}
	return nil, fmt.Errorf("invalid AES key or buffer is not in ZDB4.0 format")
}

// DecryptZDB decrypts a downloaded ".db.crypt" (ZDB4.0) backup into its
// plaintext container (header + table of contents + XZ stream). privateKey
// is the RSA key of the sync session, encryptedKey the base64 `encrypted_key`
// of the syncmsg_info event. Unpacking the XZ stream is out of scope (the JS
// cipher module stops here too, and the Go standard library has no XZ reader).
func DecryptZDB(privateKey, encryptedKey string, data []byte) ([]byte, error) {
	rsaPlain, err := decryptWithPrivateKey(privateKey, encryptedKey)
	if err != nil {
		return nil, fmt.Errorf("decrypt encrypted_key: %w", err)
	}
	aesKey, err := deriveZdbAESKey(rsaPlain)
	if err != nil {
		return nil, err
	}
	return decryptZdbBuffer(data, aesKey)
}

// ZDBEntry is one SQLite file listed in a ZDB4.0 table of contents.
type ZDBEntry struct {
	Name string `json:"name"`
	Size uint32 `json:"size"`
}

// ParseZDBHeader ports parseZdbHeader: it reads the table of contents of a
// decrypted ZDB4.0 container and returns the entries ("<uid>.db" /
// "group_<gid>.db") and the offset where the XZ stream starts.
func ParseZDBHeader(plain []byte) ([]ZDBEntry, int, error) {
	const countOffset = 14
	if len(plain) < countOffset+4 || !bytes.HasPrefix(plain, []byte(zdbMagic)) {
		return nil, 0, fmt.Errorf("buffer is not a valid decrypted ZDB4.0 container")
	}
	count := binary.BigEndian.Uint32(plain[countOffset:])
	if count > 100000 {
		return nil, 0, fmt.Errorf("ZDB4.0 header entry count exceeds safety limit (%d)", count)
	}
	offset := countOffset + 4
	entries := make([]ZDBEntry, 0, min(int(count), 1024))
	for i := uint32(0); i < count; i++ {
		if offset+4 > len(plain) {
			return nil, 0, fmt.Errorf("truncated ZDB4.0 header while reading entry name length")
		}
		nameLen := int(binary.BigEndian.Uint32(plain[offset:]))
		if nameLen > 4096 || offset+4+nameLen+4 > len(plain) {
			return nil, 0, fmt.Errorf("truncated or invalid ZDB4.0 header while reading entry metadata")
		}
		rawName := strings.TrimRight(string(plain[offset+4:offset+4+nameLen]), "\x00")
		name := rawName
		if i := strings.LastIndexAny(rawName, `/\`); i >= 0 && rawName[i+1:] != "" {
			name = rawName[i+1:]
		}
		if strings.Contains(name, "..") || name == "." {
			return nil, 0, fmt.Errorf("unsafe entry name in ZDB4.0 header: %s", rawName)
		}
		size := binary.BigEndian.Uint32(plain[offset+4+nameLen:])
		entries = append(entries, ZDBEntry{Name: name, Size: size})
		offset += 4 + nameLen + 4
	}
	return entries, offset, nil
}
