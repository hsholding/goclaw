package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"

	"github.com/nextlevelbuilder/goclaw/internal/gdrive"
)

// DriveUploadTool puts a workspace file on Google Drive and returns a link
// that keeps working after the chat platform drops its own copy — Zalo, for
// one, deletes attachments after a while, so a file sent today is gone from
// the conversation later.
//
// Attachments do not need it: the channel layer already uploads every outgoing
// attachment and appends its link to the message (channels.attachMediaLinks).
// Calling this tool for a file that is also being sent made the same link
// appear twice, so it is only for a link without the file itself.
//
// The file is shared as "anyone with the link can view", so only put content
// here that may be seen by whoever receives the link.
type DriveUploadTool struct {
	workspace       string
	restrict        bool
	allowedPrefixes []string
	deniedPrefixes  []string
	// client builds a Drive client on demand, so a gateway with no Google
	// account connected still starts and simply reports the feature as off.
	client DriveClientFactory
}

// DriveClientFactory returns a ready Drive client, or gdrive.ErrNotConnected.
type DriveClientFactory func(ctx context.Context) (*gdrive.Client, error)

// DriveUploadAware tools receive the factory after construction.
type DriveUploadAware interface {
	SetDriveClientFactory(DriveClientFactory)
}

func NewDriveUploadTool(workspace string, restrict bool) *DriveUploadTool {
	return &DriveUploadTool{workspace: workspace, restrict: restrict}
}

func (t *DriveUploadTool) SetDriveClientFactory(f DriveClientFactory) { t.client = f }

// AllowPaths adds prefixes that may be read even under workspace restriction.
func (t *DriveUploadTool) AllowPaths(prefixes ...string) {
	t.allowedPrefixes = append(t.allowedPrefixes, prefixes...)
}

// DenyPaths blocks prefixes outright.
func (t *DriveUploadTool) DenyPaths(prefixes ...string) {
	t.deniedPrefixes = append(t.deniedPrefixes, prefixes...)
}

func (t *DriveUploadTool) Name() string { return "drive_upload" }

func (t *DriveUploadTool) Description() string {
	return "Upload a workspace file to Google Drive and get a shareable link that does not expire. " +
		"Files you send as attachments already get this link added to the message automatically, " +
		"so do not call this tool for them and do not paste their link yourself. " +
		"Use it only when the person needs a link WITHOUT receiving the file itself. " +
		"The link is public — anyone holding it can view the file — so do not upload anything private. " +
		"Uploading the same file twice returns the first link instead of making a copy."
}

func (t *DriveUploadTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path": map[string]any{
				"type":        "string",
				"description": "Path of the file to upload (relative to the workspace, or absolute).",
			},
			"name": map[string]any{
				"type":        "string",
				"description": "Optional name to show in Drive. Defaults to the file's own name.",
			},
			"folder": map[string]any{
				"type":        "string",
				"description": "Optional folder name in Drive to put the file in. Created if missing.",
			},
		},
		"required": []string{"path"},
	}
}

func (t *DriveUploadTool) Execute(ctx context.Context, args map[string]any) *Result {
	if t.client == nil {
		return ErrorResult("drive_upload: Google Drive is not available on this gateway")
	}
	path, _ := args["path"].(string)
	if path == "" {
		return ErrorResult("drive_upload: path is required")
	}

	workspace := ToolWorkspaceFromCtx(ctx)
	if workspace == "" {
		workspace = t.workspace
	}
	resolved, err := resolvePathWithAllowed(path, workspace,
		effectiveRestrict(ctx, t.restrict), allowedWithTeamWorkspace(ctx, t.allowedPrefixes))
	if err != nil {
		return ErrorResult("drive_upload: cannot access path: " + err.Error())
	}
	if err := checkDeniedPath(resolved, workspace, t.deniedPrefixes); err != nil {
		return ErrorResult("drive_upload: " + err.Error())
	}
	fi, err := os.Stat(resolved)
	if err != nil {
		return ErrorResult(fmt.Sprintf("drive_upload: file not found: %s", path))
	}
	if !fi.Mode().IsRegular() {
		return ErrorResult(fmt.Sprintf("drive_upload: not a regular file: %s", path))
	}

	client, err := t.client(ctx)
	if err != nil {
		if err == gdrive.ErrNotConnected {
			return ErrorResult("drive_upload: no Google account is connected yet. Ask the owner to connect one in the dashboard, then try again.")
		}
		return ErrorResult("drive_upload: " + err.Error())
	}

	opts := gdrive.UploadOptions{
		Name:   stringArg(args, "name"),
		Public: true,
		Reuse:  true,
	}
	if folder := stringArg(args, "folder"); folder != "" {
		folderID, err := client.EnsureFolder(ctx, folder, "")
		if err != nil {
			return ErrorResult("drive_upload: " + err.Error())
		}
		opts.FolderID = folderID
	}

	file, err := client.UploadFile(ctx, resolved, opts)
	if err != nil {
		slog.Warn("drive_upload failed", "path", path, "error", err)
		if gdrive.IsAuthExpired(err) {
			return ErrorResult("drive_upload: the Google Drive connection has expired. Tell the owner to reconnect the Google account in the dashboard; do not retry until they have.")
		}
		return ErrorResult("drive_upload: " + err.Error())
	}
	slog.Info("drive_upload", "name", file.Name, "id", file.ID, "size", file.Size)

	out, _ := json.Marshal(map[string]any{
		"name":          file.Name,
		"size_bytes":    file.Size,
		"link":          file.ViewLink,
		"download_link": file.DownloadLink,
		"note":          "Share the link with the person so they can open the file later. Anyone with the link can view it.",
	})
	return NewResult(string(out))
}
