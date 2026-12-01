package protocol

import (
	"encoding/base64"
	"encoding/json"
)

// SecretKey is a base64-encoded secret key from Zalo login.
type SecretKey string

func (s SecretKey) Bytes() []byte {
	decoded, err := base64.StdEncoding.DecodeString(string(s))
	if err != nil {
		return nil
	}
	return decoded
}

// LoginInfo from getLoginInfo response (AES-CBC encrypted).
type LoginInfo struct {
	UID             string          `json:"uid"`
	ZPWEnk          string          `json:"zpw_enk"`
	ZpwWebsocket    []string        `json:"zpw_ws"`
	ZpwServiceMapV3 ZpwServiceMapV3 `json:"zpw_service_map_v3"`
}

// ZpwServiceMapV3 holds Zalo service endpoint URLs.
type ZpwServiceMapV3 struct {
	Chat      []string `json:"chat"`
	Group     []string `json:"group"`
	File      []string `json:"file"`
	Profile   []string `json:"profile"`
	GroupPoll []string `json:"group_poll"`

	// All holds every service key Zalo returned (reaction, friend, sticker,
	// group_cloud_message, ...), so newer APIs can resolve their base URL
	// without a struct change. Populated by UnmarshalJSON.
	All map[string][]string `json:"-"`
}

// UnmarshalJSON keeps the named fields above and additionally captures every
// service key into All. Keys whose value is not a string array are skipped
// rather than failing the login.
func (m *ZpwServiceMapV3) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	m.All = make(map[string][]string, len(raw))
	for k, v := range raw {
		var urls []string
		if json.Unmarshal(v, &urls) != nil {
			continue
		}
		m.All[k] = urls
	}
	m.Chat = m.All["chat"]
	m.Group = m.All["group"]
	m.File = m.All["file"]
	m.Profile = m.All["profile"]
	m.GroupPoll = m.All["group_poll"]
	return nil
}

// Service returns the first base URL for a service key, or "".
func (m *ZpwServiceMapV3) Service(key string) string {
	if m == nil {
		return ""
	}
	if urls := m.All[key]; len(urls) > 0 {
		return urls[0]
	}
	var urls []string
	switch key {
	case "chat":
		urls = m.Chat
	case "group":
		urls = m.Group
	case "file":
		urls = m.File
	case "profile":
		urls = m.Profile
	case "group_poll":
		urls = m.GroupPoll
	}
	if len(urls) > 0 {
		return urls[0]
	}
	return ""
}

// ServerInfo from getServerInfo response.
type ServerInfo struct {
	Settings *Settings `json:"settings"`
}

// UnmarshalJSON handles Zalo's typo: "setttings" (3 t's) vs "settings".
func (s *ServerInfo) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for _, k := range []string{"settings", "setttings"} {
		if v, ok := raw[k]; ok {
			return json.Unmarshal(v, &s.Settings)
		}
	}
	return nil
}

// Settings holds server-provided configuration.
type Settings struct {
	Features  Features          `json:"features"`
	Keepalive KeepaliveSettings `json:"keepalive"`
}

type Features struct {
	Socket    SocketSettings    `json:"socket"`
	Sharefile SharefileSettings `json:"sharefile"`
}

// SharefileSettings carries Zalo's server-side upload limits. zca-js reads the
// same block (settings.features.sharefile) to size upload chunks.
type SharefileSettings struct {
	ChunkSizeFile     int64    // bytes per upload chunk
	MaxSizeShareFile  int64    // max file size in MB (max_size_share_file_v3)
	MaxFile           int      // max attachments per send
	RestrictedExtFile []string // extensions Zalo refuses
}

// UnmarshalJSON is deliberately tolerant: this block is optional for GoClaw,
// so an unexpected shape must never fail the login. Unknown or malformed
// fields are left at zero and callers fall back to conservative defaults.
func (s *SharefileSettings) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	s.ChunkSizeFile = rawToInt64(raw["chunk_size_file"])
	s.MaxSizeShareFile = rawToInt64(raw["max_size_share_file_v3"])
	s.MaxFile = int(rawToInt64(raw["max_file"]))
	if v, ok := raw["restricted_ext_file"]; ok {
		var exts []string
		if json.Unmarshal(v, &exts) == nil {
			s.RestrictedExtFile = exts
		}
	}
	return nil
}

// rawToInt64 reads a JSON number or numeric string; returns 0 on anything else.
func rawToInt64(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var n json.Number
	if json.Unmarshal(raw, &n) != nil {
		return 0
	}
	if i, err := n.Int64(); err == nil {
		return i
	}
	if f, err := n.Float64(); err == nil {
		return int64(f)
	}
	return 0
}

type SocketSettings struct {
	PingInterval     int                          `json:"ping_interval"`
	Retries          map[string]SocketRetryConfig `json:"retries"`
	CloseAndRetry    []int                        `json:"close_and_retry_codes"`
	RotateErrorCodes []int                        `json:"rotate_error_codes"`
}

type SocketRetryConfig struct {
	Max   *int  `json:"max,omitempty"`
	Times []int `json:"times"`
}

// UnmarshalJSON handles Zalo's OneOrMany pattern: value can be int or []int.
func (r *SocketRetryConfig) UnmarshalJSON(data []byte) error {
	type Alias struct {
		Max   *int            `json:"max,omitempty"`
		Times json.RawMessage `json:"times"`
	}
	var a Alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	r.Max = a.Max
	// Try []int first
	if err := json.Unmarshal(a.Times, &r.Times); err != nil {
		// Try single int
		var single int
		if err2 := json.Unmarshal(a.Times, &single); err2 != nil {
			return err
		}
		r.Times = []int{single}
	}
	return nil
}

type KeepaliveSettings struct {
	AlwaysKeepalive   uint `json:"alway_keepalive"`
	KeepaliveDuration uint `json:"keepalive_duration"`
}

// --- Zalo API response types ---

// Response is the generic Zalo API response envelope.
type Response[T any] struct {
	ErrorCode    int    `json:"error_code"`
	ErrorMessage string `json:"error_message"`
	Data         T      `json:"data"`
}

// QRGeneratedData from QR code generation response.
type QRGeneratedData struct {
	Code  string `json:"code"`
	Image string `json:"image"` // base64-encoded PNG with data URI prefix
}

// QRScannedData from QR waiting-scan response.
type QRScannedData struct {
	Avatar      string `json:"avatar"`
	DisplayName string `json:"display_name"`
}

// QRUserInfo from getUserInfo response.
type QRUserInfo struct {
	Logged bool     `json:"logged"`
	Info   UserInfo `json:"info"`
}

// UserInfo holds basic Zalo user info.
type UserInfo struct {
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
}
