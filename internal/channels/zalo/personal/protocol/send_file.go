package protocol

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FileUploadResult holds the response from uploading a file to Zalo's file service.
type FileUploadResult struct {
	FileID       string      `json:"fileId"`
	FileURL      string      `json:"fileUrl"`      // populated from WS callback
	ClientFileID json.Number `json:"clientFileId"` // Zalo may return string or number
	ChunkID      int         `json:"chunkId"`
	Finished     int         `json:"finished"`

	// Set by caller.
	TotalSize int    `json:"-"`
	FileName  string `json:"-"`
	Checksum  string `json:"-"` // MD5 hex
}

// uploadCallbackTimeout bounds the wait for the file_done WebSocket event.
// Large files take Zalo a while to process; softty's zca-js waits 5 minutes.
const uploadCallbackTimeout = 2 * time.Minute

// UploadFile uploads a non-image file to Zalo's file service.
// The upload response only contains fileId; the fileUrl arrives via WebSocket callback.
// The caller must provide the Listener so we can register a callback for the fileUrl.
func UploadFile(ctx context.Context, sess *Session, ln *Listener, threadID string, threadType ThreadType, filePath string) (*FileUploadResult, error) {
	if err := checkFileSize(sess, filePath); err != nil {
		return nil, err
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("zalo_personal: read file: %w", err)
	}

	fileName := filepath.Base(filePath)
	totalSize := len(data)

	plain, err := uploadChunked(ctx, sess, "upload file", "asyncfile/upload",
		threadID, threadType, fileName, data, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}

	var result FileUploadResult
	if err := json.Unmarshal(plain, &result); err != nil {
		return nil, fmt.Errorf("zalo_personal: parse file upload result: %w", err)
	}

	result.TotalSize = totalSize
	result.FileName = fileName

	// Compute MD5 checksum
	h := md5Hash(data)
	result.Checksum = h

	// Wait for fileUrl from WebSocket callback
	if ln != nil && result.FileID != "" && result.FileID != "-1" {
		urlCh := ln.RegisterUploadCallback(result.FileID)
		select {
		case fileURL := <-urlCh:
			if fileURL == "" {
				// The listener drains pending callbacks with "" when the
				// socket drops; sending a file message without a URL would
				// deliver a broken attachment.
				return nil, fmt.Errorf("zalo_personal: connection lost while waiting for file upload callback (fileId=%s)", result.FileID)
			}
			result.FileURL = fileURL
		case <-time.After(uploadCallbackTimeout):
			ln.CancelUploadCallback(result.FileID)
			return nil, fmt.Errorf("zalo_personal: timeout waiting for file upload callback (fileId=%s)", result.FileID)
		case <-ctx.Done():
			ln.CancelUploadCallback(result.FileID)
			return nil, ctx.Err()
		}
	}

	return &result, nil
}

// SendFile sends a previously uploaded file as a message.
func SendFile(ctx context.Context, sess *Session, threadID string, threadType ThreadType, upload *FileUploadResult) (string, error) {
	fileURL := getServiceURL(sess, "file")
	if fileURL == "" {
		return "", fmt.Errorf("zalo_personal: no file service URL")
	}

	ext := strings.TrimPrefix(filepath.Ext(upload.FileName), ".")

	params := map[string]any{
		"fileId":      upload.FileID,
		"checksum":    upload.Checksum,
		"checksumSha": "",
		"extention":   ext, // Zalo typo: "extention" not "extension"
		"totalSize":   upload.TotalSize,
		"fileName":    upload.FileName,
		"clientId":    upload.ClientFileID.String(),
		"fType":       1,
		"fileCount":   0,
		"fdata":       "{}",
		"fileUrl":     upload.FileURL,
		"zsource":     -1,
		"ttl":         0,
	}
	if threadType == ThreadTypeGroup {
		params["grid"] = threadID
	} else {
		params["toid"] = threadID
	}

	pathPrefix := "/api/message/"
	if threadType == ThreadTypeGroup {
		pathPrefix = "/api/group/"
	}
	data, err := callAPI(ctx, sess, apiCall{
		Op:      "send file",
		Service: "file",
		Path:    pathPrefix + "asyncfile/msg",
		Method:  http.MethodPost,
		Payload: params,
		Query:   map[string]any{"nretry": 0},
	})
	if err != nil {
		return "", err
	}
	return parseMsgID(data, "send file")
}

// md5Hash returns the MD5 hex digest. Required by Zalo's file upload API checksum field.
func md5Hash(data []byte) string {
	h := md5.Sum(data)
	return hex.EncodeToString(h[:])
}
