package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/url"
)

const tokenBytes = 32

// NewToken returns a random secret and its hash. Only the hash goes into the
// database.
func NewToken() (token string, hash []byte) {
	b := make([]byte, tokenBytes)
	_, _ = rand.Read(b) // It never fails.
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token)
}

// HashToken returns the SHA-256 of a token.
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// Link builds a one-time link. The token is in the fragment, so the browser
// does not send it to a server and it never reaches a log.
func Link(publicURL *url.URL, path, token string) string {
	return publicURL.Scheme + "://" + publicURL.Host + path + "#" + token
}
