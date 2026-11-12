package mediaretention

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/nextlevelbuilder/goclaw/internal/gdrive"
)

// DriveArchive stores expiring media in Google Drive.
//
// The client is built on each call rather than held, because the Google
// account can be connected, reconnected or revoked while the gateway runs: a
// client captured at start-up would keep failing with a credential nobody uses
// any more. Building one is cheap next to an upload.
type DriveArchive struct {
	// Client returns a ready Drive client, or gdrive.ErrNotConnected.
	Client func(ctx context.Context) (*gdrive.Client, error)
	// FolderName is the Drive folder archived media goes into. It keeps the
	// sweep's output out of the folder the bot shares links from.
	FolderName string
	// folderID caches the resolved folder between calls within one process.
	folderID string
}

// DefaultArchiveFolder is where archived media lands in Drive.
const DefaultArchiveFolder = "GoClaw Media Archive"

// Has reports whether Drive already holds a file with this content hash.
func (d *DriveArchive) Has(ctx context.Context, sha256Hex string) (bool, error) {
	client, err := d.Client(ctx)
	if err != nil {
		return false, err
	}
	found, err := client.FindByHash(ctx, sha256Hex)
	if err != nil {
		return false, err
	}
	return found != nil, nil
}

// Put uploads the file to Drive.
//
// The copy is deliberately NOT shared: this is an archive of whatever people
// happened to send the bot, which is not the same thing as the files the bot
// publishes a link to. Anything meant to be shared is uploaded with a link by
// the send path or by the drive_upload tool, and Reuse means this sweep finds
// that copy instead of making a second one.
func (d *DriveArchive) Put(ctx context.Context, path string) error {
	client, err := d.Client(ctx)
	if err != nil {
		return err
	}
	folderID, err := d.archiveFolder(ctx, client)
	if err != nil {
		return err
	}
	if _, err := client.UploadFile(ctx, path, gdrive.UploadOptions{
		Name:     filepath.Base(path),
		FolderID: folderID,
		Public:   false,
		Reuse:    true,
	}); err != nil {
		return fmt.Errorf("media retention: archive %s: %w", filepath.Base(path), err)
	}
	return nil
}

// archiveFolder resolves (and creates on first use) the Drive folder archived
// media goes into.
func (d *DriveArchive) archiveFolder(ctx context.Context, client *gdrive.Client) (string, error) {
	if d.folderID != "" {
		return d.folderID, nil
	}
	name := d.FolderName
	if name == "" {
		name = DefaultArchiveFolder
	}
	id, err := client.EnsureFolder(ctx, name, "")
	if err != nil {
		return "", fmt.Errorf("media retention: archive folder: %w", err)
	}
	d.folderID = id
	return id, nil
}
