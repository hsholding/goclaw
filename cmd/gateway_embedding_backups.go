package cmd

import (
	"context"
	"log/slog"
	"os"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/config"
	"github.com/nextlevelbuilder/goclaw/internal/memory"
	"github.com/nextlevelbuilder/goclaw/internal/providers"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// EmbeddingFallbackDisabledEnv turns the extra keys off, leaving the chosen
// embedding provider on its own.
const EmbeddingFallbackDisabledEnv = "GOCLAW_EMBEDDING_FALLBACK_DISABLED"

// withEmbeddingBackups wraps the chosen embedding provider so that a second
// API key takes over when the first one's quota runs out.
//
// Memory and semantic search stop working the moment embedding does, and a
// single free-tier key runs out regularly. Another key for the SAME model
// costs nothing to configure and keeps the feature alive.
//
// Which providers qualify: enabled, of the same provider type as the primary
// (a Gemini key cannot serve an OpenAI model), and built against the primary's
// own model name so every key in the chain produces comparable vectors. The
// chain refuses anything whose model differs, because mixing two models'
// vectors in one store is what silently broke semantic search here before.
func withEmbeddingBackups(
	ctx context.Context,
	providerStore store.ProviderStore,
	providerReg *providers.Registry,
	primary memory.EmbeddingProvider,
	primaryName string,
) memory.EmbeddingProvider {
	if primary == nil {
		return nil
	}
	if v := strings.TrimSpace(os.Getenv(EmbeddingFallbackDisabledEnv)); v == "true" || v == "1" {
		return primary
	}
	if providerStore == nil {
		return primary
	}

	primaryRecord, err := providerStore.GetProviderByName(ctx, primaryName)
	if err != nil || primaryRecord == nil {
		return primary
	}

	all, err := providerStore.ListProviders(ctx)
	if err != nil {
		slog.Debug("embedding fallback: could not list providers", "error", err)
		return primary
	}

	// Build every candidate against the primary's model, so a key that serves
	// it ends up in the chain and a key that does not fails loudly at
	// construction rather than quietly writing incompatible vectors.
	modelCfg := &config.MemoryConfig{EmbeddingModel: primary.Model()}

	var backups []memory.EmbeddingProvider
	for _, dbp := range all {
		switch {
		case dbp.Name == primaryName,
			!dbp.Enabled,
			dbp.ProviderType != primaryRecord.ProviderType,
			store.NoEmbeddingTypes[dbp.ProviderType]:
			continue
		}
		candidate := buildEmbeddingProvider(&dbp, store.ParseEmbeddingSettings(dbp.Settings), modelCfg, providerReg)
		if candidate == nil {
			continue
		}
		backups = append(backups, candidate)
	}
	if len(backups) == 0 {
		return primary
	}
	return memory.NewFallbackEmbeddingProvider(primary, backups...)
}
