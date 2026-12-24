// Package webhooks sends the events of the webhooks and has the WebhookService.
//
// A change of content writes its events with the package outbox, in its own
// transaction. The dispatcher of this package collects them and sends the
// requests, in the format of Standard Webhooks
// (https://www.standardwebhooks.com).
//
// The address of a webhook can have a secret part, so it goes to no log and no
// error. A log has at most the host.
package webhooks

import (
	"net/http"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/secret"
)

// SecretPurpose names the key of the signing secrets of the webhooks.
const SecretPurpose = "webhook secret"

// Webhooks sends and manages the webhooks of all tenants.
type Webhooks struct {
	db      *db.DB
	secrets *secret.Box
	// allowPrivate permits addresses of private and local networks.
	allowPrivate bool
	sender       sender
}

// New makes a Webhooks. database and secrets can be nil in tests that call no
// method which needs them.
func New(database *db.DB, secrets *secret.Box, allowPrivate bool) *Webhooks {
	return &Webhooks{
		db: database, secrets: secrets, allowPrivate: allowPrivate,
		sender: sender{client: &http.Client{
			Transport:     newTransport(allowPrivate, nil),
			CheckRedirect: noRedirects,
		}},
	}
}
