package domain

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// NewID generates a short, collision-resistant identifier prefixed with a
// domain label. It uses crypto/rand so IDs are unpredictable across processes.
func NewID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s_%s", prefix, hex.EncodeToString(b[:]))
}
