package facebook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// messengerMaxAttachmentBytes is Meta's Send API limit for an uploaded file.
	messengerMaxAttachmentBytes = 25 << 20
	// attachmentUploadTimeout replaces the 15s client timeout for uploads:
	// a 25 MB file on a slow uplink takes longer than a JSON call.
	attachmentUploadTimeout = 2 * time.Minute
)

// Attachment kinds accepted by the Messenger Send API.
const (
	AttachmentImage = "image"
	AttachmentVideo = "video"
	AttachmentAudio = "audio"
	AttachmentFile  = "file"
)

// ErrAttachmentTooLarge is returned for files over the Messenger limit.
var ErrAttachmentTooLarge = errors.New("facebook: attachment larger than 25 MB")

// AttachmentKind maps a MIME type to the Messenger attachment type.
func AttachmentKind(mimeType string) string {
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	switch {
	case strings.HasPrefix(mt, "image/"):
		return AttachmentImage
	case strings.HasPrefix(mt, "video/"):
		return AttachmentVideo
	case strings.HasPrefix(mt, "audio/"):
		return AttachmentAudio
	default:
		return AttachmentFile
	}
}

// mimeFor returns the given MIME type, or one guessed from the file name.
func mimeFor(mimeType, name string) string {
	if mimeType != "" {
		return mimeType
	}
	if mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); mt != "" {
		return mt
	}
	return "application/octet-stream"
}

func validAttachmentKind(kind string) bool {
	switch kind {
	case AttachmentImage, AttachmentVideo, AttachmentAudio, AttachmentFile:
		return true
	}
	return false
}

type sendAttachmentResult struct {
	MessageID    string `json:"message_id"`
	AttachmentID string `json:"attachment_id"`
}

// SendAttachment uploads a local file to the recipient with the Send API
// (multipart/form-data, is_reusable=true). Returns the message id and the
// reusable attachment id. Files over 25 MB are refused before any upload.
func (g *GraphClient) SendAttachment(ctx context.Context, recipientID, kind, filePath, filename string) (messageID, attachmentID string, err error) {
	if !validAttachmentKind(kind) {
		return "", "", fmt.Errorf("facebook: unknown attachment kind %q", kind)
	}
	info, err := os.Stat(filePath)
	if err != nil {
		return "", "", fmt.Errorf("facebook: attachment: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("facebook: attachment %q is not a regular file", filePath)
	}
	if info.Size() > messengerMaxAttachmentBytes {
		return "", "", fmt.Errorf("%w (%s is %.1f MB)", ErrAttachmentTooLarge, filepath.Base(filePath), float64(info.Size())/(1<<20))
	}
	if filename == "" {
		filename = filepath.Base(filePath)
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return "", "", fmt.Errorf("facebook: attachment: %w", err)
	}
	if len(data) > messengerMaxAttachmentBytes { // grew after Stat
		return "", "", ErrAttachmentTooLarge
	}

	recipient, _ := json.Marshal(map[string]string{"id": recipientID})
	message, _ := json.Marshal(map[string]any{
		"attachment": map[string]any{
			"type":    kind,
			"payload": map[string]any{"is_reusable": true},
		},
	})

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("recipient", string(recipient)); err != nil {
		return "", "", err
	}
	if err := mw.WriteField("message", string(message)); err != nil {
		return "", "", err
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "filedata", "filename": filename}))
	partType := mimeFor("", filename)
	if partType == "application/octet-stream" {
		partType = mimeFor("", filePath)
	}
	h.Set("Content-Type", partType)
	part, err := mw.CreatePart(h)
	if err != nil {
		return "", "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", "", err
	}
	if err := mw.Close(); err != nil {
		return "", "", err
	}

	client := &http.Client{Timeout: attachmentUploadTimeout}
	if g.httpClient != nil {
		client.Transport = g.httpClient.Transport
	}
	resp, err := g.doRequestBody(ctx, client, http.MethodPost, "/me/messages", buf.Bytes(), mw.FormDataContentType())
	if err != nil {
		return "", "", err
	}
	var out sendAttachmentResult
	if err := json.Unmarshal(resp, &out); err != nil {
		return "", "", fmt.Errorf("facebook: parse send attachment result: %w", err)
	}
	return out.MessageID, out.AttachmentID, nil
}

// SendAttachmentID re-sends an attachment uploaded earlier by its id.
func (g *GraphClient) SendAttachmentID(ctx context.Context, recipientID, kind, attachmentID string) (string, error) {
	if !validAttachmentKind(kind) {
		return "", fmt.Errorf("facebook: unknown attachment kind %q", kind)
	}
	if attachmentID == "" {
		return "", fmt.Errorf("facebook: empty attachment id")
	}
	body := map[string]any{
		"recipient": map[string]string{"id": recipientID},
		"message": map[string]any{
			"attachment": map[string]any{
				"type":    kind,
				"payload": map[string]string{"attachment_id": attachmentID},
			},
		},
	}
	data, err := g.doRequest(ctx, http.MethodPost, "/me/messages", body)
	if err != nil {
		return "", err
	}
	var out sendAttachmentResult
	if err := json.Unmarshal(data, &out); err != nil {
		return "", fmt.Errorf("facebook: parse send attachment result: %w", err)
	}
	return out.MessageID, nil
}

// SendAttachmentURL sends a file Meta fetches itself from a public URL.
func (g *GraphClient) SendAttachmentURL(ctx context.Context, recipientID, kind, fileURL string) (string, error) {
	if !validAttachmentKind(kind) {
		return "", fmt.Errorf("facebook: unknown attachment kind %q", kind)
	}
	body := map[string]any{
		"recipient": map[string]string{"id": recipientID},
		"message": map[string]any{
			"attachment": map[string]any{
				"type":    kind,
				"payload": map[string]any{"url": fileURL, "is_reusable": true},
			},
		},
	}
	data, err := g.doRequest(ctx, http.MethodPost, "/me/messages", body)
	if err != nil {
		return "", err
	}
	var out sendAttachmentResult
	if err := json.Unmarshal(data, &out); err != nil {
		return "", fmt.Errorf("facebook: parse send attachment result: %w", err)
	}
	return out.MessageID, nil
}

// attachmentCacheKey identifies one version of a file: a changed file gets
// a new key and is uploaded again.
func attachmentCacheKey(path string, info os.FileInfo) string {
	return fmt.Sprintf("%s|%d|%d", path, info.Size(), info.ModTime().UnixNano())
}

// SendFile sends a local file, reusing the cached attachment id when the
// same file (path, size, mtime) was uploaded before by this client. If the
// cached id is rejected, the file is uploaded again.
func (g *GraphClient) SendFile(ctx context.Context, recipientID, filePath, filename, mimeType string) (string, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return "", fmt.Errorf("facebook: attachment: %w", err)
	}
	kind := AttachmentKind(mimeFor(mimeType, filePath))
	key := kind + "|" + attachmentCacheKey(filePath, info)

	if v, ok := g.attachments.Load(key); ok {
		id, _ := v.(string)
		mid, err := g.SendAttachmentID(ctx, recipientID, kind, id)
		if err == nil {
			return mid, nil
		}
		if IsAuthError(err) || IsRateLimitError(err) || isMessagingWindowError(err) || ctx.Err() != nil {
			return "", err
		}
		slog.Warn("facebook: cached attachment rejected; uploading again", "file", filepath.Base(filePath), "err", err)
		g.attachments.Delete(key)
	}

	mid, attID, err := g.SendAttachment(ctx, recipientID, kind, filePath, filename)
	if err != nil {
		return "", err
	}
	if attID != "" {
		g.attachments.Store(key, attID)
	}
	return mid, nil
}

func isMessagingWindowError(err error) bool {
	var ge *graphAPIError
	return errors.As(err, &ge) && ge.code == 551
}
