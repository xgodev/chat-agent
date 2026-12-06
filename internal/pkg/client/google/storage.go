package google

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Storage is the Cloud Storage XML API host.
const Storage = "https://storage.googleapis.com"

// UserFolder returns the folder of user under prefix: the lowercased email hashed, so object
// names reveal nobody and each user only reaches their own objects.
func UserFolder(prefix, user string) string {
	digest := sha256.Sum256([]byte(strings.ToLower(user)))
	return prefix + "/" + hex.EncodeToString(digest[:])
}

// Quote escapes s for an object path the way the Python bot did (urllib's quote with "/"
// safe), so the objects it saved keep their names.
func Quote(s string) string {
	var quoted strings.Builder
	for _, b := range []byte(s) {
		if b < 0x80 && (b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.IndexByte("_.-~/", b) >= 0) {
			quoted.WriteByte(b)
			continue
		}
		quoted.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{b})))
	}
	return quoted.String()
}
