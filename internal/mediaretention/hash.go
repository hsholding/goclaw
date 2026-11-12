package mediaretention

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

// hashFile returns the SHA-256 of a file's contents, in the same lowercase hex
// form the Drive client records on each upload. Matching that form is what
// lets the sweep ask "is this already archived?" without keeping a ledger of
// its own that could drift out of step with Drive.
func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("media retention: open %s: %w", path, err)
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("media retention: read %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
