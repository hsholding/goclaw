package cmd

import (
	"context"
	"log/slog"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/config"
	"github.com/nextlevelbuilder/goclaw/internal/gdrive"
	"github.com/nextlevelbuilder/goclaw/internal/mediaretention"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// bytesPerGB converts the configured gigabyte budget to bytes.
const bytesPerGB = int64(1) << 30

// startMediaRetention starts the background sweep that keeps cached
// attachments within their age and size budget.
//
// The sweep looks under the workspace but touches only the attachment
// directories (`.uploads`, `.media`) — the rest of the workspace is the
// agent's own files and is never a candidate. See mediaretention.Config.Dirs.
//
// It is skipped silently when there is nothing to sweep or nowhere to archive
// to: no workspace, no Google account connected yet, or retention switched
// off. A gateway with no Drive connection keeps every file, which is the safe
// default — the sweep never deletes anything Drive does not already hold.
func startMediaRetention(ctx context.Context, cfg *config.Config, workspace string, pgStores *store.Stores) {
	if cfg == nil || workspace == "" {
		return
	}
	if cfg.Media.Disabled {
		slog.Info("media retention is switched off; attachments are kept on local disk for ever")
		return
	}
	if pgStores == nil || pgStores.ConfigSecrets == nil {
		return
	}
	secrets := pgStores.ConfigSecrets

	archive := &mediaretention.DriveArchive{
		Client: func(ctx context.Context) (*gdrive.Client, error) {
			return gdrive.NewFromStore(ctx, secrets)
		},
	}

	var maxAge time.Duration
	if days := cfg.Media.EffectiveRetentionDays(); days > 0 {
		maxAge = time.Duration(days) * 24 * time.Hour
	}
	var maxBytes int64
	if gb := cfg.Media.EffectiveMaxGB(); gb > 0 {
		maxBytes = int64(gb) * bytesPerGB
	}

	sweeper := mediaretention.New(mediaretention.Config{
		Root:     workspace,
		MaxAge:   maxAge,
		MaxBytes: maxBytes,
		Interval: time.Duration(cfg.Media.EffectiveSweepHours()) * time.Hour,
	}, archive)
	if sweeper == nil {
		return
	}
	go sweeper.Run(ctx)
}
