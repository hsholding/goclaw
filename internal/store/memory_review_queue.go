package store

import (
	"path/filepath"
	"strings"
)

// MemoryReviewQueuePath is the memory document where an agent files
// proposals (knowledge, lessons, skill or rule changes) from people who may
// not change its memory themselves, until the owner approves them. It is
// never indexed: an unapproved proposal must not come back from memory
// search as a fact in someone else's answer.
const MemoryReviewQueuePath = "memory/cho-duyet.md"

// IsUnindexedMemoryPath reports whether a memory document must stay out of
// the search index (chunks and embeddings).
func IsUnindexedMemoryPath(path string) bool {
	clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	return clean == MemoryReviewQueuePath
}
