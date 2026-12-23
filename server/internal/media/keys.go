package media

import (
	"regexp"
	"uuid"
)

// The files of one asset are in the folder {tenant key}/{asset ID}/. Each upload
// has its own folder {file ID} there, with the file "original" and the resized
// pictures, for example "w640.webp". The file ID is new for each upload, so no
// object is written two times.
const original = "original"

func fileKey(tenantKey string, asset, file uuid.UUID, name string) string {
	return fileFolder(tenantKey, asset, file) + name
}

func fileFolder(tenantKey string, asset, file uuid.UUID) string {
	return assetFolder(tenantKey, asset) + file.String() + "/"
}

func assetFolder(tenantKey string, asset uuid.UUID) string {
	return tenantKey + "/" + asset.String() + "/"
}

const uuidPattern = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`

var storedKey = regexp.MustCompile(`^[a-z0-9]{10}/` + uuidPattern + `/` + uuidPattern +
	`/(original|w[0-9]{1,5}\.(avif|webp|jpg))$`)

// OwnKey tells if the key has the form of a file that this package stores.
func OwnKey(key string) bool { return storedKey.MatchString(key) }
