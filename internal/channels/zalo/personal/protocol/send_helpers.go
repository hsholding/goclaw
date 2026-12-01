package protocol

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
)

// maxUploadSize is the fallback maximum file size for Zalo uploads (25 MB),
// used when the server settings do not provide max_size_share_file_v3.
const maxUploadSize = 25 * 1024 * 1024

// uploadLimit returns the max upload size in bytes for this session: Zalo's
// own max_size_share_file_v3 when known, otherwise the 25 MB fallback.
func uploadLimit(sess *Session) int64 {
	if sess != nil && sess.Settings != nil {
		if mb := sess.Settings.Features.Sharefile.MaxSizeShareFile; mb > 0 {
			return mb * 1024 * 1024
		}
	}
	return maxUploadSize
}

// uploadChunkSize returns the chunk size Zalo asks clients to use, or 0 when
// unknown (the whole file is then sent as a single chunk, as before).
func uploadChunkSize(sess *Session) int64 {
	if sess != nil && sess.Settings != nil {
		return sess.Settings.Features.Sharefile.ChunkSizeFile
	}
	return 0
}

// checkFileSize validates that the file exists and is within the upload size limit.
func checkFileSize(sess *Session, filePath string) error {
	limit := uploadLimit(sess)
	fi, err := os.Stat(filePath)
	if err != nil {
		// Log directory contents for diagnostics when file is missing.
		dir := filepath.Dir(filePath)
		if entries, dirErr := os.ReadDir(dir); dirErr == nil {
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			slog.Warn("zalo_personal: file stat failed, dir listing",
				"path", filePath, "dir", dir, "contents", names, "error", err)
		}
		return fmt.Errorf("zalo_personal: stat file: %w", err)
	}
	if fi.Size() > limit {
		return fmt.Errorf("zalo_personal: file too large: %d bytes (max %d)", fi.Size(), limit)
	}
	return nil
}

// uploadChunked posts a file to Zalo's file service in one or more chunks
// (zca-js uploadAttachment). endpoint is "photo_original/upload" or
// "asyncfile/upload". It returns the decrypted response of the chunk that
// completed the upload. With an unknown chunk size, or a file that fits in
// one chunk, exactly one request is sent — identical to the previous
// single-chunk behaviour.
func uploadChunked(ctx context.Context, sess *Session, op, endpoint, threadID string, threadType ThreadType, fileName string, data []byte, clientID int64) (json.RawMessage, error) {
	fileURL := getServiceURL(sess, "file")
	if fileURL == "" {
		return nil, fmt.Errorf("zalo_personal: no file service URL")
	}
	totalSize := int64(len(data))
	chunkSize := uploadChunkSize(sess)
	if chunkSize <= 0 || chunkSize > totalSize {
		chunkSize = totalSize
	}
	totalChunk := 1
	if chunkSize > 0 {
		totalChunk = int((totalSize + chunkSize - 1) / chunkSize)
	}
	if totalChunk < 1 {
		totalChunk = 1
	}

	pathPrefix := "/api/message/"
	typeParam := "2"
	if threadType == ThreadTypeGroup {
		pathPrefix = "/api/group/"
		typeParam = "11"
	}

	var final json.RawMessage
	for i := 0; i < totalChunk; i++ {
		start := int64(i) * chunkSize
		end := min(start+chunkSize, totalSize)

		params := map[string]any{
			"totalChunk": totalChunk,
			"fileName":   fileName,
			"clientId":   clientID,
			"totalSize":  totalSize,
			"imei":       sess.IMEI,
			"isE2EE":     0,
			"jxl":        0,
			"chunkId":    i + 1,
		}
		if threadType == ThreadTypeGroup {
			params["grid"] = threadID
		} else {
			params["toid"] = threadID
		}
		encParams, err := encryptPayload(sess, params)
		if err != nil {
			return nil, fmt.Errorf("zalo_personal: encrypt %s params: %w", op, err)
		}
		uploadURL := makeURL(sess, fileURL+pathPrefix+endpoint, map[string]any{
			"type":   typeParam,
			"params": encParams,
		}, true)

		body, contentType, err := buildMultipartBody("chunkContent", fileName, data[start:end])
		if err != nil {
			return nil, fmt.Errorf("zalo_personal: build multipart: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, body)
		if err != nil {
			return nil, err
		}
		setDefaultHeaders(req, sess)
		req.Header.Set("Content-Type", contentType)

		plain, err := doUploadRequest(sess, req, op)
		if err != nil {
			if totalChunk > 1 {
				return nil, fmt.Errorf("chunk %d/%d: %w", i+1, totalChunk, err)
			}
			return nil, err
		}
		final = plain
	}
	return final, nil
}

// doUploadRequest sends one upload request and returns the decrypted data.
func doUploadRequest(sess *Session, req *http.Request, op string) (json.RawMessage, error) {
	resp, err := sess.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: %s: %w", op, err)
	}
	defer resp.Body.Close()

	var envelope Response[*string]
	if err := readJSON(resp, &envelope); err != nil {
		return nil, fmt.Errorf("zalo_personal: parse %s response: %w", op, err)
	}
	if envelope.ErrorCode != 0 {
		return nil, &APIError{Op: op, Code: envelope.ErrorCode, Message: envelope.ErrorMessage}
	}
	if envelope.Data == nil {
		return nil, fmt.Errorf("zalo_personal: empty %s response", op)
	}
	return decryptData(sess, op, *envelope.Data)
}

// FlexBool handles JSON fields that may be bool (true/false) or number (0/1).
type FlexBool bool

func (b *FlexBool) UnmarshalJSON(data []byte) error {
	switch string(data) {
	case "true", "1":
		*b = true
	default:
		*b = false
	}
	return nil
}

// buildMultipartBody creates a multipart/form-data body with a single file field.
func buildMultipartBody(fieldName, fileName string, data []byte) (io.Reader, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	boundary := "----GoClaw" + randomBoundary()
	if err := w.SetBoundary(boundary); err != nil {
		return nil, "", err
	}

	part, err := w.CreateFormFile(fieldName, fileName)
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(data); err != nil {
		return nil, "", err
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}

	return &buf, w.FormDataContentType(), nil
}

func randomBoundary() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
