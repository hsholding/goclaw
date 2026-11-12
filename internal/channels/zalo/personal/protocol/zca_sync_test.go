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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSyncDomainComplete(t *testing.T) {
	want := []string{
		"cancelPullMobile", "deleteMobileMsgSnapshot", "downloadTransferSync", "getBackupMsgInfo",
		"getCrossDbInfo", "getSyncData", "pullMobile", "requestSyncFromPhone",
		"submitSyncMediaActions", "uploadBackupChunk",
	}
	if got := APIDomains()["sync"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("sync domain APIs = %v, want %v", got, want)
	}
}

func TestSyncWireFormat(t *testing.T) {
	chunk := filepath.Join(t.TempDir(), "chunk.bin")
	if err := os.WriteFile(chunk, []byte("CHUNK-BYTES"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		call   func(ctx context.Context, a *API) (Raw, error)
		method string
		path   string
		params map[string]any // nil = no params expected
		query  map[string]string
	}{
		{
			name: "cancelPullMobile",
			call: func(ctx context.Context, a *API) (Raw, error) {
				return a.CancelPullMobile(ctx, CancelPullMobileParams{PublicKey: "PUB"})
			},
			method: http.MethodGet, path: "/api/message/cancel_pull_mobile_msg",
			params: map[string]any{"pc_name": "Web", "public_key": "PUB", "imei": "imei-test"},
			query:  map[string]string{"nretry": "0", "zpw_type": "30"},
		},
		{
			name: "deleteMobileMsgSnapshot",
			call: func(ctx context.Context, a *API) (Raw, error) {
				return a.DeleteMobileMsgSnapshot(ctx, DeleteMobileMsgSnapshotParams{PublicKey: "PUB"})
			},
			method: http.MethodGet, path: "/api/message/delete_snapshot_mobile_msg",
			params: map[string]any{"public_key": "PUB", "imei": "imei-test"},
		},
		{
			name: "getBackupMsgInfo",
			call: func(ctx context.Context, a *API) (Raw, error) {
				return a.GetBackupMsgInfo(ctx, GetBackupMsgInfoParams{})
			},
			method: http.MethodGet, path: "/api/message/get_backupmsginfo",
			query: map[string]string{"zpw_type": "30"},
		},
		{
			name: "getCrossDbInfo defaults",
			call: func(ctx context.Context, a *API) (Raw, error) {
				return a.GetCrossDbInfo(ctx, GetCrossDbInfoParams{})
			},
			method: http.MethodGet, path: "/api/message/get_crossdb",
			params: map[string]any{"pc_name": "Web", "sync_session": ""},
		},
		{
			name: "getCrossDbInfo explicit",
			call: func(ctx context.Context, a *API) (Raw, error) {
				return a.GetCrossDbInfo(ctx, GetCrossDbInfoParams{PCName: "PC-1", SyncSession: "sess"})
			},
			method: http.MethodGet, path: "/api/message/get_crossdb",
			params: map[string]any{"pc_name": "PC-1", "sync_session": "sess"},
		},
		{
			name: "pullMobile defaults",
			call: func(ctx context.Context, a *API) (Raw, error) {
				return a.PullMobile(ctx, PullMobileParams{PublicKey: "PUB"})
			},
			method: http.MethodGet, path: "/api/message/pull_mobile_msg",
			params: map[string]any{"pc_name": "Web", "public_key": "PUB", "from_seq_id": float64(0),
				"is_retry": float64(0), "min_seq_id": float64(0), "temp_key": "", "imei": "imei-test"},
			query: map[string]string{"nretry": "0", "zpw_type": "30"},
		},
		{
			name: "pullMobile explicit",
			call: func(ctx context.Context, a *API) (Raw, error) {
				return a.PullMobile(ctx, PullMobileParams{PublicKey: "PUB", PCName: "PC", FromSeqID: 7,
					IsRetry: 1, MinSeqID: 3, TempKey: "tk"})
			},
			method: http.MethodGet, path: "/api/message/pull_mobile_msg",
			params: map[string]any{"pc_name": "PC", "public_key": "PUB", "from_seq_id": float64(7),
				"is_retry": float64(1), "min_seq_id": float64(3), "temp_key": "tk", "imei": "imei-test"},
		},
		{
			name: "requestSyncFromPhone with caller keys",
			call: func(ctx context.Context, a *API) (Raw, error) {
				return a.RequestSyncFromPhone(ctx, RequestSyncFromPhoneParams{
					PublicKeyBase64: "MYPUB", PrivateKey: "MYPRIV", TempKey: "tk", PCName: "Laptop"})
			},
			method: http.MethodGet, path: "/api/message/pull_mobile_msg",
			params: map[string]any{"pc_name": "Laptop", "public_key": "MYPUB", "from_seq_id": float64(0),
				"is_retry": float64(0), "min_seq_id": float64(0), "temp_key": "tk", "imei": "imei-test"},
		},
		{
			name: "submitSyncMediaActions",
			call: func(ctx context.Context, a *API) (Raw, error) {
				return a.SubmitSyncMediaActions(ctx, SubmitSyncMediaActionsParams{
					SyncList: json.RawMessage(`[ {"act": 1, "id": "9007199254740993"} ]`)})
			},
			method: http.MethodPost, path: "/api/sync_action/media",
			params: map[string]any{"syncList": `[{"act":1,"id":"9007199254740993"}]`, "imei": "imei-test"},
		},
		{
			name: "uploadBackupChunk raw body",
			call: func(ctx context.Context, a *API) (Raw, error) {
				return a.UploadBackupChunk(ctx, UploadBackupChunkParams{FilePath: chunk})
			},
			method: http.MethodPost, path: "/api/backuppc2mb/upload",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := callAndCapture(t, tc.call)
			if c.Method != tc.method || c.Path != tc.path {
				t.Errorf("got %s %s, want %s %s", c.Method, c.Path, tc.method, tc.path)
			}
			if tc.params == nil {
				if c.Params != nil || c.Query.Has("params") {
					t.Errorf("expected no params, got %v", c.Params)
				}
			} else if !reflect.DeepEqual(c.Params, tc.params) {
				t.Errorf("params = %s, want %v", paramsJSON(t, c), tc.params)
			}
			for k, v := range tc.query {
				if c.Query.Get(k) != v {
					t.Errorf("query %s = %q, want %q", k, c.Query.Get(k), v)
				}
			}
		})
	}
}

func TestSyncSubmitMediaActionsOmitsMissingList(t *testing.T) {
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.SubmitSyncMediaActions(ctx, SubmitSyncMediaActionsParams{})
	})
	if _, has := c.Params["syncList"]; has {
		t.Errorf("syncList must be omitted when not given: %v", c.Params)
	}
}

func TestSyncUploadBackupChunkMultipart(t *testing.T) {
	chunk := filepath.Join(t.TempDir(), "chunk.bin")
	if err := os.WriteFile(chunk, []byte("CHUNK-BYTES"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := callAndCapture(t, func(ctx context.Context, a *API) (Raw, error) {
		return a.UploadBackupChunk(ctx, UploadBackupChunkParams{
			FilePath: chunk, FieldName: "chunkContent", Fields: map[string]string{"idx": "3"}})
	})
	body := string(c.Body)
	for _, want := range []string{`name="chunkContent"`, `filename="chunk.bin"`, "CHUNK-BYTES", `name="idx"`} {
		if !strings.Contains(body, want) {
			t.Errorf("multipart body lacks %q", want)
		}
	}
	if c.Query.Has("params") {
		t.Error("uploadBackupChunk must not send params")
	}
}

func TestSyncValidation(t *testing.T) {
	a := NewAPI(NewSession(), nil)
	ctx := context.Background()
	calls := map[string]func() (Raw, error){
		"cancelPullMobile":        func() (Raw, error) { return a.CancelPullMobile(ctx, CancelPullMobileParams{}) },
		"deleteMobileMsgSnapshot": func() (Raw, error) { return a.DeleteMobileMsgSnapshot(ctx, DeleteMobileMsgSnapshotParams{}) },
		"pullMobile":              func() (Raw, error) { return a.PullMobile(ctx, PullMobileParams{}) },
		"uploadBackupChunk":       func() (Raw, error) { return a.UploadBackupChunk(ctx, UploadBackupChunkParams{}) },
		"downloadTransferSync": func() (Raw, error) {
			return a.DownloadTransferSync(ctx, DownloadTransferSyncParams{Key: "k"})
		},
		"downloadTransferSync scheme": func() (Raw, error) {
			return a.DownloadTransferSync(ctx, DownloadTransferSyncParams{URL: "file:///etc/passwd"})
		},
		"downloadTransferSync metadata": func() (Raw, error) {
			return a.DownloadTransferSync(ctx, DownloadTransferSyncParams{URL: "http://169.254.169.254/latest"})
		},
	}
	for name, fn := range calls {
		if _, err := fn(); err == nil || !strings.HasPrefix(err.Error(), "zalo_personal: ") {
			t.Errorf("%s: expected a validation error, got %v", name, err)
		}
	}
}

// The nretry value of getBackupMsgInfo / getCrossDbInfo is a request header.
func TestSyncNretryHeader(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path+" nretry="+r.Header.Get("nretry"))
		_, _ = w.Write([]byte(`{"error_code":0,"data":null}`))
	}))
	defer srv.Close()
	_, sess := newFakeZalo(t)
	sess.LoginInfo.ZpwServiceMapV3.All["file"] = []string{srv.URL}
	a := NewAPI(sess, nil)
	if _, err := a.GetBackupMsgInfo(context.Background(), GetBackupMsgInfoParams{Nretry: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.GetCrossDbInfo(context.Background(), GetCrossDbInfoParams{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"/api/message/get_backupmsginfo nretry=2", "/api/message/get_crossdb nretry=0"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// The dead endpoint answers 404; that must surface as an error, not a panic.
func TestSyncGetBackupMsgInfo404(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	_, sess := newFakeZalo(t)
	sess.LoginInfo.ZpwServiceMapV3.All["file"] = []string{srv.URL}
	_, err := NewAPI(sess, nil).GetBackupMsgInfo(context.Background(), GetBackupMsgInfoParams{})
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected a 404 error, got %v", err)
	}
}

func TestSyncRequestSyncFromPhoneGeneratesKeys(t *testing.T) {
	f, sess := newFakeZalo(t)
	raw, err := NewAPI(sess, nil).RequestSyncFromPhone(context.Background(), RequestSyncFromPhoneParams{})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Success          bool   `json:"success"`
		PCName           string `json:"pcName"`
		PublicKeyBase64  string `json:"publicKeyBase64"`
		PrivateKeyBase64 string `json:"privateKeyBase64"`
		PublicKey        string `json:"publicKey"`
		PrivateKey       string `json:"privateKey"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if !out.Success || out.PCName != "Web" {
		t.Errorf("unexpected result: %+v", out)
	}
	if got := f.last().Params["public_key"]; got != out.PublicKeyBase64 {
		t.Errorf("public_key sent = %v, returned %q", got, out.PublicKeyBase64)
	}
	der, err := base64.StdEncoding.DecodeString(out.PublicKeyBase64)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		t.Fatalf("public key is not SPKI DER: %v", err)
	}
	rsaPub, ok := pub.(*rsa.PublicKey)
	if !ok || rsaPub.N.BitLen() != 2048 {
		t.Fatalf("expected an RSA-2048 public key, got %T", pub)
	}
	if !strings.HasPrefix(out.PublicKey, "-----BEGIN PUBLIC KEY-----") ||
		!strings.HasPrefix(out.PrivateKey, "-----BEGIN PRIVATE KEY-----") {
		t.Error("PEM keys have unexpected headers")
	}
	block, _ := pem.Decode([]byte(out.PublicKey))
	if block == nil || !bytes.Equal(block.Bytes, der) {
		t.Error("PEM and base64 public keys differ")
	}
	for _, k := range []string{out.PrivateKey, out.PrivateKeyBase64} {
		priv, err := parseRSAPrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		if priv.N.Cmp(rsaPub.N) != 0 {
			t.Error("private key does not match public key")
		}
	}
}

func TestSyncDownloadTransferSync(t *testing.T) {
	blob := []byte{0, 1, 2, 0xff, 0xfe}
	var gotURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURL = r.URL.String()
		if r.URL.Query().Get("sig") == "bad" {
			http.Error(w, "nope", http.StatusForbidden)
			return
		}
		_, _ = w.Write(blob)
	}))
	defer srv.Close()
	old := syncTransferBase
	syncTransferBase = srv.URL
	defer func() { syncTransferBase = old }()

	a := NewAPI(NewSession(), nil)
	decode := func(raw Raw) []byte {
		var out struct {
			Size int    `json:"size"`
			Data string `json:"data"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		b, _ := base64.StdEncoding.DecodeString(out.Data)
		if out.Size != len(b) {
			t.Errorf("size %d != %d", out.Size, len(b))
		}
		return b
	}

	// {key, exp, sig} form through the dynamic entry point, exp as a number.
	raw, err := a.Call(context.Background(), "downloadTransferSync", json.RawMessage(`{"key":"k 1","exp":1700000000,"sig":"s"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decode(raw), blob) {
		t.Error("downloaded bytes differ")
	}
	if gotURL != "/api/transfer-sync-v2/download?exp=1700000000&key=k+1&sig=s" {
		t.Errorf("unexpected download URL %q", gotURL)
	}

	// Bare URL string, as the JS accepts.
	urlJSON, _ := json.Marshal(srv.URL + "/some/blob?x=1")
	raw, err = a.Call(context.Background(), "downloadTransferSync", urlJSON)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decode(raw), blob) || gotURL != "/some/blob?x=1" {
		t.Errorf("URL form failed: url=%q", gotURL)
	}

	if _, err := a.DownloadTransferSync(context.Background(), DownloadTransferSyncParams{Key: "k", Exp: "1", Sig: "bad"}); err == nil ||
		!strings.Contains(err.Error(), "403") {
		t.Errorf("expected a 403 error, got %v", err)
	}
}

// buildZDB returns a plaintext ZDB4.0 container and its encrypted form.
func buildZDB(t *testing.T, aesKey []byte, entries []ZDBEntry, total int, prefix int) (plain, enc []byte) {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("ZDB4.0")
	b.Write(make([]byte, 8)) // bytes 6..13
	_ = binary.Write(&b, binary.BigEndian, uint32(len(entries)))
	for _, e := range entries {
		_ = binary.Write(&b, binary.BigEndian, uint32(len(e.Name)))
		b.WriteString(e.Name)
		_ = binary.Write(&b, binary.BigEndian, e.Size)
	}
	for b.Len() < total {
		b.WriteByte(byte(b.Len() * 7))
	}
	plain = b.Bytes()
	if len(plain)%16 != 0 {
		t.Fatalf("fixture length %d is not a multiple of 16", len(plain))
	}
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		t.Fatal(err)
	}
	enc = make([]byte, prefix+len(plain))
	for off := 0; off < len(plain); off += zdbChunkSize {
		end := min(off+zdbChunkSize, len(plain))
		cipher.NewCBCEncrypter(block, make([]byte, 16)).CryptBlocks(enc[prefix+off:prefix+end], plain[off:end])
	}
	return plain, enc
}

func TestSyncZDBCipher(t *testing.T) {
	kp, err := generateRSASyncKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	priv, err := parseRSAPrivateKey(kp.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("\x00\x01\xab\xcd\xef0123456789A-extra-bytes-ignored")
	encKey, err := rsa.EncryptPKCS1v15(rand.Reader, &priv.PublicKey, secret)
	if err != nil {
		t.Fatal(err)
	}
	encKeyB64 := base64.StdEncoding.EncodeToString(encKey)

	aesKey, err := deriveZdbAESKey(secret)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.ToUpper(hex.EncodeToString(secret[:16])); string(aesKey) != want || len(aesKey) != 32 {
		t.Fatalf("aes key = %q, want %q", aesKey, want)
	}
	if _, err := deriveZdbAESKey(secret[:15]); err == nil {
		t.Error("short RSA plaintext must be rejected")
	}

	entries := []ZDBEntry{{Name: "1000.db", Size: 4096}, {Name: "dir/group_42.db\x00\x00", Size: 123456}}
	wantEntries := []ZDBEntry{{Name: "1000.db", Size: 4096}, {Name: "group_42.db", Size: 123456}}
	for _, prefix := range []int{0, 4} {
		// 3 chunks: two full 64KB chunks plus a partial one.
		plain, enc := buildZDB(t, aesKey, entries, 2*zdbChunkSize+4096, prefix)
		// Trailing garbage shorter than a block is ignored, as in the JS.
		got, err := DecryptZDB(kp.PrivateKeyBase64, encKeyB64, append(enc, 1, 2, 3))
		if err != nil {
			t.Fatalf("prefix %d: %v", prefix, err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("prefix %d: decrypted container differs", prefix)
		}
		gotEntries, xz, err := ParseZDBHeader(got)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(gotEntries, wantEntries) {
			t.Errorf("entries = %+v, want %+v", gotEntries, wantEntries)
		}
		if wantXZ := 18 + (4 + 7 + 4) + (4 + 17 + 4); xz != wantXZ {
			t.Errorf("xzOffset = %d, want %d", xz, wantXZ)
		}
	}

	// Wrong AES key: magic check fails.
	_, enc := buildZDB(t, aesKey, entries, 4096, 0)
	if _, err := decryptZdbBuffer(enc, bytes.Repeat([]byte("B"), 32)); err == nil {
		t.Error("wrong key must be rejected")
	}
	// Header guards.
	if _, _, err := ParseZDBHeader([]byte("not a zdb container at all")); err == nil {
		t.Error("bad magic must be rejected")
	}
	bad, _ := buildZDB(t, aesKey, []ZDBEntry{{Name: "a/..", Size: 1}}, 64, 0)
	if _, _, err := ParseZDBHeader(bad); err == nil {
		t.Error("unsafe entry name must be rejected")
	}
	trunc, _ := buildZDB(t, aesKey, entries, 64, 0)
	if _, _, err := ParseZDBHeader(trunc[:30]); err == nil {
		t.Error("truncated header must be rejected")
	}
}

func TestSyncGetSyncData(t *testing.T) {
	kp, err := generateRSASyncKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	priv, _ := parseRSAPrivateKey(kp.PrivateKey)
	secret := bytes.Repeat([]byte{0x5a}, 16)
	encKey, _ := rsa.EncryptPKCS1v15(rand.Reader, &priv.PublicKey, secret)
	encKeyB64 := base64.StdEncoding.EncodeToString(encKey)
	aesKey, _ := deriveZdbAESKey(secret)
	plain, enc := buildZDB(t, aesKey, []ZDBEntry{{Name: "1000.db", Size: 10}}, zdbChunkSize+32, 0)

	var hdr http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr = r.Header.Clone()
		if r.URL.Path != "/backup.bin" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(enc)
	}))
	defer srv.Close()

	sess := NewSession()
	a := NewAPI(sess, nil)
	dir := filepath.Join(t.TempDir(), "nested", "out")

	raw, err := a.GetSyncData(context.Background(), GetSyncDataParams{
		URL: srv.URL + "/backup.bin", EncryptedKey: encKeyB64, FileName: "msg_1", FileSize: int64(len(enc)),
		ChecksumCode: "cs", FromSeqID: 5, IsFullTransfer: 1, SavePath: dir, PrivateKey: kp.PrivateKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Success bool `json:"success"`
		Data    struct {
			FilePath     string `json:"file_path"`
			EncryptedKey string `json:"encrypted_key"`
			Metadata     struct {
				FileName       string `json:"file_name"`
				FromSeqID      int64  `json:"from_seq_id"`
				IsFullTransfer int    `json:"is_full_transfer"`
			} `json:"metadata"`
			Decrypted struct {
				FilePath string     `json:"file_path"`
				Entries  []ZDBEntry `json:"entries"`
				XZOffset int        `json:"xz_offset"`
			} `json:"decrypted"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if !out.Success || out.Data.FilePath != filepath.Join(dir, "msg_1.db.crypt") ||
		out.Data.Metadata.FileName != "msg_1.db.crypt" || out.Data.EncryptedKey != encKeyB64 ||
		out.Data.Metadata.FromSeqID != 5 || out.Data.Metadata.IsFullTransfer != 1 {
		t.Errorf("unexpected result: %s", raw)
	}
	if b, err := os.ReadFile(out.Data.FilePath); err != nil || !bytes.Equal(b, enc) {
		t.Errorf("saved file differs (err=%v)", err)
	}
	if out.Data.Decrypted.FilePath != filepath.Join(dir, "msg_1.zdb") || len(out.Data.Decrypted.Entries) != 1 ||
		out.Data.Decrypted.Entries[0].Name != "1000.db" || out.Data.Decrypted.XZOffset != 33 {
		t.Errorf("unexpected decrypted info: %s", raw)
	}
	if b, err := os.ReadFile(out.Data.Decrypted.FilePath); err != nil || !bytes.Equal(b, plain) {
		t.Errorf("decrypted file differs (err=%v)", err)
	}
	if hdr.Get("Sec-Fetch-Mode") != "no-cors" || hdr.Get("Pragma") != "no-cache" || hdr.Get("User-Agent") != sess.UserAgent {
		t.Errorf("unexpected download headers: %v", hdr)
	}

	// returnStream: nothing on disk, body returned inline.
	raw, err = a.GetSyncData(context.Background(), GetSyncDataParams{
		URL: srv.URL + "/backup.bin", FileName: "msg_2", ReturnStream: true, SavePath: dir})
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Success bool `json:"success"`
		Stream  struct {
			Data     string `json:"data"`
			Response struct {
				Status int `json:"status"`
			} `json:"response"`
		} `json:"stream"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if b, _ := base64.StdEncoding.DecodeString(st.Stream.Data); !st.Success || st.Stream.Response.Status != 200 || !bytes.Equal(b, enc) {
		t.Errorf("unexpected stream result")
	}
	if _, err := os.Stat(filepath.Join(dir, "msg_2.db.crypt")); !os.IsNotExist(err) {
		t.Error("returnStream must not write a file")
	}

	// Failure: JS-shaped body plus a Go error.
	raw, err = a.GetSyncData(context.Background(), GetSyncDataParams{URL: srv.URL + "/gone", FileName: "x", SavePath: dir})
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("expected an HTTP 404 error, got %v", err)
	}
	var fail struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(raw, &fail) != nil || fail.Success || !strings.Contains(fail.Error, "HTTP 404") {
		t.Errorf("unexpected failure body: %s", raw)
	}
}
