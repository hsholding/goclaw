package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func init() {
	register("getConversationMedia", "media", (*API).GetConversationMedia)
	register("getMediaStorePreview", "media", (*API).GetMediaStorePreview)
	register("getPersonalMedia", "media", (*API).GetPersonalMedia)
	register("getPersonalMediaPreview", "media", (*API).GetPersonalMediaPreview)
	register("removeConversationMedia", "media", (*API).RemoveConversationMedia)
	register("removePersonalMedia", "media", (*API).RemovePersonalMedia)
	register("uploadAttachment", "media", (*API).UploadAttachment)
	register("voiceToText", "media", (*API).VoiceToText)
}

// mediaStoreSend2Me is the service-map key zca-js reads for the "My Cloud"
// (Send2Me) media store: api.zpwServiceMap.media_store_send2me[0].
const mediaStoreSend2Me = "media_store_send2me"

// mediaAIFeaturesFallback is zca-js ZALO_DOMAINS.AI_FEATURES_FALLBACK, used
// when the service map has no ai_features entry.
const mediaAIFeaturesFallback = "https://tt-ai-features-wpa.chat.zalo.me"

func mediaIntOr(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

// mediaRawOrNil maps an absent raw JSON value to nil so the key is omitted,
// like a JS undefined.
func mediaRawOrNil(r json.RawMessage) any {
	if len(bytes.TrimSpace(r)) == 0 {
		return nil
	}
	return r
}

// mediaStrOrNil omits an empty string, like a JS undefined.
func mediaStrOrNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// mediaGroupID strips the "g" prefix some callers put on group IDs.
func mediaGroupID(id string) string { return strings.TrimPrefix(id, "g") }

// mediaPostQuery is the shape of the media-store preview/remove endpoints:
// a body-less POST with the encrypted params in the QUERY string
// (JS: utils.request(utils.makeURL(url, {params}), {method: "POST"})).
func (a *API) mediaPostQuery(ctx context.Context, op, service, path string, payload map[string]any) (Raw, error) {
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	enc, err := encryptPayload(a.sess, compact(payload))
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: encrypt %s payload: %w", op, err)
	}
	return a.do(ctx, req{Op: op, Service: service, Path: path, Method: http.MethodPost,
		NoParams: true, Query: map[string]any{"params": enc}})
}

// GetConversationMediaParams: GroupID (or ThreadID as a fallback) is
// required. MediaType is "media" (default), "file" or "link"; Limit defaults
// to 20. LastID is sent verbatim (number or string) for paging.
type GetConversationMediaParams struct {
	GroupID     string          `json:"groupId"`
	ThreadID    string          `json:"threadId"`
	MediaType   string          `json:"mediaType"`
	Limit       *int            `json:"limit"`
	LastID      json.RawMessage `json:"lastId"`
	LastFetchID *int64          `json:"lastFetchId"`
}

// GetConversationMedia ports zca-js media.getConversationMedia.
// GET {media_store}/api/mediastore/list (cmd 11841)
func (a *API) GetConversationMedia(ctx context.Context, p GetConversationMediaParams) (Raw, error) {
	groupID := p.GroupID
	if groupID == "" {
		groupID = p.ThreadID
	}
	if groupID == "" {
		return nil, fmt.Errorf("zalo_personal: getConversationMedia: missing groupId")
	}
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	mediaType := p.MediaType
	if mediaType == "" {
		mediaType = "media"
	}
	payload := map[string]any{
		"media_type": mediaType,
		"group_id":   mediaGroupID(groupID),
		"limit":      mediaIntOr(p.Limit, 20),
		"imei":       a.sess.IMEI,
		"last_id":    mediaRawOrNil(p.LastID),
	}
	if p.LastFetchID != nil {
		payload["lastFetchId"] = *p.LastFetchID
	}
	return a.get(ctx, "getConversationMedia", "media_store", "/api/mediastore/list", payload)
}

// GetMediaStorePreviewParams: Limit defaults to 50.
type GetMediaStorePreviewParams struct {
	GroupID string `json:"groupId"`
	Limit   *int   `json:"limit"`
}

// GetMediaStorePreview ports zca-js media.getMediaStorePreview.
// POST {media_store}/api/mediastore/preview (cmd 11843) — params in the query string, no body
func (a *API) GetMediaStorePreview(ctx context.Context, p GetMediaStorePreviewParams) (Raw, error) {
	if p.GroupID == "" {
		return nil, fmt.Errorf("zalo_personal: getMediaStorePreview: missing groupId")
	}
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	return a.mediaPostQuery(ctx, "getMediaStorePreview", "media_store", "/api/mediastore/preview", map[string]any{
		"limit":    mediaIntOr(p.Limit, 50),
		"group_id": mediaGroupID(p.GroupID),
		"imei":     a.sess.IMEI,
	})
}

// GetPersonalMediaParams: MediaType is "media" (default), "file" or "link";
// Limit defaults to 20. LastID is sent verbatim (number or string).
type GetPersonalMediaParams struct {
	MediaType   string          `json:"mediaType"`
	Limit       *int            `json:"limit"`
	LastID      json.RawMessage `json:"lastId"`
	LastFetchID *int64          `json:"lastFetchId"`
}

// GetPersonalMedia ports zca-js media.getPersonalMedia.
// GET {media_store_send2me}/api/media/oneone/list (cmd 12220)
func (a *API) GetPersonalMedia(ctx context.Context, p GetPersonalMediaParams) (Raw, error) {
	mediaType := p.MediaType
	if mediaType == "" {
		mediaType = "media"
	}
	payload := map[string]any{
		"media_type": mediaType,
		"limit":      mediaIntOr(p.Limit, 20),
		"last_id":    mediaRawOrNil(p.LastID),
	}
	if p.LastFetchID != nil {
		payload["lastFetchId"] = *p.LastFetchID
	}
	return a.get(ctx, "getPersonalMedia", mediaStoreSend2Me, "/api/media/oneone/list", payload)
}

// GetPersonalMediaPreviewParams: Limit defaults to 50.
type GetPersonalMediaPreviewParams struct {
	Limit *int `json:"limit"`
}

// GetPersonalMediaPreview ports zca-js media.getPersonalMediaPreview.
// POST {media_store_send2me}/api/media/oneone/preview (cmd 12221) — params in the query string, no body
func (a *API) GetPersonalMediaPreview(ctx context.Context, p GetPersonalMediaPreviewParams) (Raw, error) {
	return a.mediaPostQuery(ctx, "getPersonalMediaPreview", mediaStoreSend2Me, "/api/media/oneone/preview", map[string]any{
		"limit": mediaIntOr(p.Limit, 50),
	})
}

// RemoveConversationMediaParams: MediaID is sent verbatim — a number, a
// string, or an array of either.
type RemoveConversationMediaParams struct {
	GroupID   string          `json:"groupId"`
	MediaType string          `json:"mediaType"`
	MediaID   json.RawMessage `json:"mediaId"`
}

// RemoveConversationMedia ports zca-js media.removeConversationMedia.
// POST {media_store}/api/mediastore/remove (cmd 11842) — params in the query string, no body
func (a *API) RemoveConversationMedia(ctx context.Context, p RemoveConversationMediaParams) (Raw, error) {
	if p.GroupID == "" {
		return nil, fmt.Errorf("zalo_personal: removeConversationMedia: missing groupId")
	}
	return a.mediaPostQuery(ctx, "removeConversationMedia", "media_store", "/api/mediastore/remove", map[string]any{
		"media_type": mediaStrOrNil(p.MediaType),
		"media_id":   mediaRawOrNil(p.MediaID),
		"group_id":   mediaGroupID(p.GroupID),
	})
}

// RemovePersonalMediaParams: MediaID is sent verbatim — a number, a string,
// or an array of either.
type RemovePersonalMediaParams struct {
	MediaType string          `json:"mediaType"`
	MediaID   json.RawMessage `json:"mediaId"`
}

// RemovePersonalMedia ports zca-js media.removePersonalMedia.
// POST {media_store_send2me}/api/media/oneone/remove (cmd 12222) — params in the query string, no body
func (a *API) RemovePersonalMedia(ctx context.Context, p RemovePersonalMediaParams) (Raw, error) {
	if p.MediaType == "" || len(bytes.TrimSpace(p.MediaID)) == 0 {
		return nil, fmt.Errorf("zalo_personal: removePersonalMedia: missing mediaType or mediaId")
	}
	return a.mediaPostQuery(ctx, "removePersonalMedia", mediaStoreSend2Me, "/api/media/oneone/remove", map[string]any{
		"media_type": p.MediaType,
		"media_id":   p.MediaID,
	})
}

// mediaSourceList decodes a JSON string or an array of strings (file paths).
type mediaSourceList []string

func (l *mediaSourceList) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '[' {
		var paths []string
		if err := json.Unmarshal(data, &paths); err != nil {
			return err
		}
		*l = paths
		return nil
	}
	var path string
	if err := json.Unmarshal(data, &path); err != nil {
		return err
	}
	*l = []string{path}
	return nil
}

// UploadAttachmentParams: Sources are local file paths (the JS in-memory
// Buffer sources are not supported). Type defaults to a user thread.
type UploadAttachmentParams struct {
	Sources  mediaSourceList `json:"sources"`
	ThreadID string          `json:"threadId"`
	Type     ThreadType      `json:"type"`
}

// UploadAttachment ports zca-js media.uploadAttachment.
// POST {file}/api/{message|group}/{photo_original/upload|asyncfile/upload}
//
// It wraps the package's UploadImage (jpg/jpeg/png/webp) and UploadFile
// (everything else), which already implement the chunked upload. The result is
// a JSON array with one object per source, shaped like the JS results:
// images carry fileType "image" plus width/height/totalSize/hdSize/finished/
// normalUrl/hdUrl/thumbUrl/chunkId/photoId/clientFileId; other files carry
// fileType "video" (.mp4) or "others" plus fileId/fileUrl/clientFileId/
// chunkId/finished/totalSize/fileName/checksum.
//
// Differences from JS: files are uploaded one after another instead of
// concurrently; non-image files need the Listener (the file URL arrives over
// the socket) and the wait is bounded by the package's uploadCallbackTimeout
// rather than 5 minutes; of the socket event only fileUrl is merged in.
func (a *API) UploadAttachment(ctx context.Context, p UploadAttachmentParams) (Raw, error) {
	if len(p.Sources) == 0 {
		return nil, fmt.Errorf("zalo_personal: uploadAttachment: missing sources")
	}
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	var sharefile SharefileSettings
	if a.sess.Settings != nil {
		sharefile = a.sess.Settings.Features.Sharefile
	}
	if sharefile.MaxFile > 0 && len(p.Sources) > sharefile.MaxFile {
		return nil, fmt.Errorf("zalo_personal: uploadAttachment: exceed maximum file of %d", sharefile.MaxFile)
	}
	if p.ThreadID == "" {
		return nil, fmt.Errorf("zalo_personal: uploadAttachment: missing threadId")
	}

	// Validate every source before uploading anything, like JS.
	for _, src := range p.Sources {
		if _, err := os.Stat(src); err != nil {
			return nil, fmt.Errorf("zalo_personal: uploadAttachment: file not found: %s", src)
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(src), "."))
		for _, restricted := range sharefile.RestrictedExtFile {
			if ext == restricted {
				return nil, fmt.Errorf("zalo_personal: uploadAttachment: file extension %q is not allowed", ext)
			}
		}
		if !IsImageFile(src) && a.ln == nil {
			return nil, fmt.Errorf("zalo_personal: uploadAttachment: uploading non-image file %q requires the listener (the file URL is delivered over the socket), but the API was created without one", filepath.Base(src))
		}
	}

	results := make([]map[string]any, 0, len(p.Sources))
	for _, src := range p.Sources {
		if IsImageFile(src) {
			img, err := UploadImage(ctx, a.sess, p.ThreadID, p.Type, src)
			if err != nil {
				return nil, err
			}
			results = append(results, map[string]any{
				"fileType":     "image",
				"width":        img.Width,
				"height":       img.Height,
				"totalSize":    img.TotalSize,
				"hdSize":       img.TotalSize,
				"finished":     bool(img.Finished),
				"normalUrl":    img.NormalURL,
				"hdUrl":        img.HDUrl,
				"thumbUrl":     img.ThumbURL,
				"chunkId":      img.ChunkID,
				"photoId":      mediaNumberOrNil(img.PhotoID),
				"clientFileId": mediaNumberOrNil(img.ClientFileID),
			})
			continue
		}
		file, err := UploadFile(ctx, a.sess, a.ln, p.ThreadID, p.Type, src)
		if err != nil {
			return nil, err
		}
		fileType := "others"
		if strings.EqualFold(filepath.Ext(src), ".mp4") {
			fileType = "video"
		}
		results = append(results, map[string]any{
			"fileType":     fileType,
			"fileId":       file.FileID,
			"fileUrl":      file.FileURL,
			"clientFileId": mediaNumberOrNil(file.ClientFileID),
			"chunkId":      file.ChunkID,
			"finished":     file.Finished,
			"totalSize":    file.TotalSize,
			"fileName":     file.FileName,
			"checksum":     file.Checksum,
		})
	}
	return json.Marshal(results)
}

// mediaNumberOrNil keeps an empty json.Number from breaking json.Marshal.
func mediaNumberOrNil(n json.Number) any {
	if n == "" {
		return nil
	}
	return n
}

// VoiceToTextParams: VoiceURL is the URL of the voice message audio file.
type VoiceToTextParams struct {
	VoiceURL string `json:"voiceUrl"`
}

// VoiceToText ports zca-js media.voiceToText.
// POST {ai_features}/api/aifeatures/voice2text (cmd 13394)
// Falls back to https://tt-ai-features-wpa.chat.zalo.me when the service map
// has no ai_features entry. The transcript itself arrives later over the
// socket (JS "voice2text_event", matched by req_id).
func (a *API) VoiceToText(ctx context.Context, p VoiceToTextParams) (Raw, error) {
	if p.VoiceURL == "" {
		return nil, fmt.Errorf("zalo_personal: voiceToText: missing voiceUrl")
	}
	if a == nil || a.sess == nil {
		return nil, fmt.Errorf("zalo_personal: API has no session")
	}
	r := req{Op: "voiceToText", Service: "ai_features", Path: "/api/aifeatures/voice2text",
		Method: http.MethodPost, Payload: map[string]any{"url": p.VoiceURL}}
	if getServiceURL(a.sess, "ai_features") == "" {
		r.BaseURL = mediaAIFeaturesFallback
	}
	return a.do(ctx, r)
}
