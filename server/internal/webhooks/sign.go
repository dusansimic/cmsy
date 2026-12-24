// The signatures of Standard Webhooks.

package webhooks

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
)

const (
	// secretPrefix marks the text of a signing secret.
	secretPrefix = "whsec_"
	// secretSize is in the range of 24 to 64 bytes of the specification.
	secretSize = 32
)

// newSecret makes the key of a signing secret.
func newSecret() []byte {
	key := make([]byte, secretSize)
	// Read never returns an error.
	_, _ = rand.Read(key)
	return key
}

// secretText is the secret as the receiver gets it.
func secretText(key []byte) string { return secretPrefix + base64.StdEncoding.EncodeToString(key) }

// sign gives one signature of the header webhook-signature. timestamp is in
// seconds since 1970.
func sign(key []byte, id string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, key)
	// A hash never returns an error.
	_, _ = mac.Write([]byte(id + "." + strconv.FormatInt(timestamp, 10) + "."))
	_, _ = mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
