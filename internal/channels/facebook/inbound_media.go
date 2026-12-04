package facebook

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// inboundMediaMax bounds one file a customer sends (Messenger's own limit is
// 25 MB).
const inboundMediaMax = 25 << 20

var ssrfCheck = tools.CheckSSRF

var inboundMediaClient = &http.Client{Timeout: 45 * time.Second}

// downloadAttachments saves what the customer sent — photos, voice notes,
// videos, files — so the bot can look at or listen to it. A file that cannot
// be fetched is skipped and logged; the bot still hears that something came.
func downloadAttachments(ctx context.Context, list []Attachment) []string {
	var out []string
	for _, a := range list {
		if a.Payload.URL == "" {
			continue
		}
		p, err := downloadAttachment(ctx, a)
		if err != nil {
			slog.Warn("facebook sales: customer attachment not downloaded", "type", a.Type, "error", err)
			continue
		}
		out = append(out, p)
	}
	return out
}

func downloadAttachment(ctx context.Context, a Attachment) (string, error) {
	if err := ssrfCheck(a.Payload.URL); err != nil {
		return "", fmt.Errorf("ssrf check: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.Payload.URL, nil)
	if err != nil {
		return "", err
	}
	resp, err := inboundMediaClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.CreateTemp("", "goclaw_fb_*"+attachmentExt(a, resp.Header.Get("Content-Type")))
	if err != nil {
		return "", err
	}
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(resp.Body, inboundMediaMax+1))
	if err == nil && n > inboundMediaMax {
		err = fmt.Errorf("file too large: over %d bytes", inboundMediaMax)
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// attachmentExt picks the file extension the agent's media handling keys on.
// Messenger serves voice notes as .mp4 audio; naming them .m4a keeps them from
// being taken for video.
func attachmentExt(a Attachment, contentType string) string {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch a.Type {
	case "audio":
		switch {
		case strings.Contains(ct, "mpeg"):
			return ".mp3"
		case strings.Contains(ct, "ogg"):
			return ".ogg"
		case strings.Contains(ct, "wav"):
			return ".wav"
		case strings.Contains(ct, "aac"):
			return ".aac"
		}
		return ".m4a"
	case "image":
		switch {
		case strings.Contains(ct, "png"):
			return ".png"
		case strings.Contains(ct, "gif"):
			return ".gif"
		case strings.Contains(ct, "webp"):
			return ".webp"
		}
		return ".jpg"
	case "video":
		return ".mp4"
	}
	if u, err := url.Parse(a.Payload.URL); err == nil {
		if ext := path.Ext(u.Path); ext != "" && len(ext) <= 6 {
			return ext
		}
	}
	return ".bin"
}
