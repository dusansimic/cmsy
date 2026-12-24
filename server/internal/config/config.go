// Package config reads the settings of cmsy from environment variables.
package config

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// DefaultListen is the listen address when CMSY_LISTEN is empty.
const DefaultListen = ":8080"

// The size of an upload in MB (1,000,000 bytes).
const (
	defaultMaxUploadMB = 100
	// The S3 upload has at most 10,000 parts of 16 MiB.
	maxMaxUploadMB = 100_000
)

const secretKeySize = 32

// Config holds all settings of the server. It contains secrets: do not log it.
type Config struct {
	DatabaseURL string
	PublicURL   *url.URL
	SecretKey   []byte
	Listen      string
	S3          S3
	// TrustedProxies are the proxies whose X-Forwarded-For header counts.
	TrustedProxies []netip.Prefix
	// MaxUpload is the largest size of an uploaded file in bytes.
	MaxUpload int64
	// WebhookAllowPrivate lets webhooks reach private and local networks.
	WebhookAllowPrivate bool
}

// S3 holds the object storage settings.
type S3 struct {
	Endpoint  string // host and port, without a scheme
	Secure    bool   // true for https
	Bucket    string
	AccessKey string
	SecretKey string
	Region    string // optional
}

// Load reads and checks all settings. The error lists every problem at once.
// Error messages never contain a value, because a value can be a secret.
func Load(getenv func(string) string) (Config, error) {
	r := reader{getenv: getenv}
	cfg := Config{
		DatabaseURL: r.databaseURL(),
		PublicURL:   r.publicURL(),
		SecretKey:   r.secretKey(),
		Listen:      r.listen(),
		S3: S3{
			Bucket:    r.required("S3_BUCKET"),
			AccessKey: r.required("S3_ACCESS_KEY"),
			SecretKey: r.required("S3_SECRET_KEY"),
			Region:    getenv("S3_REGION"),
		},
		TrustedProxies: r.trustedProxies(),
		MaxUpload:      r.maxUpload(),

		WebhookAllowPrivate: r.flag("CMSY_WEBHOOK_ALLOW_PRIVATE"),
	}
	cfg.S3.Endpoint, cfg.S3.Secure = r.s3Endpoint()

	if err := errors.Join(r.errs...); err != nil {
		return Config{}, fmt.Errorf("invalid configuration:\n%w", err)
	}
	return cfg, nil
}

// LoadDatabaseURL reads only DATABASE_URL, for commands that need no more.
func LoadDatabaseURL(getenv func(string) string) (string, error) {
	r := reader{getenv: getenv}
	databaseURL := r.databaseURL()
	if err := errors.Join(r.errs...); err != nil {
		return "", fmt.Errorf("invalid configuration:\n%w", err)
	}
	return databaseURL, nil
}

// Admin are the settings of the admin commands.
type Admin struct {
	DatabaseURL string
	PublicURL   *url.URL
}

// LoadAdmin reads only DATABASE_URL and CMSY_PUBLIC_URL.
func LoadAdmin(getenv func(string) string) (Admin, error) {
	r := reader{getenv: getenv}
	admin := Admin{DatabaseURL: r.databaseURL(), PublicURL: r.publicURL()}
	if err := errors.Join(r.errs...); err != nil {
		return Admin{}, fmt.Errorf("invalid configuration:\n%w", err)
	}
	return admin, nil
}

type reader struct {
	getenv func(string) string
	errs   []error
}

func (r *reader) fail(name, problem string) {
	r.errs = append(r.errs, fmt.Errorf("%s %s", name, problem))
}

func (r *reader) required(name string) string {
	v := r.getenv(name)
	if v == "" {
		r.fail(name, "is not set")
	}
	return v
}

func (r *reader) databaseURL() string {
	v := r.required("DATABASE_URL")
	if v != "" {
		if _, err := pgxpool.ParseConfig(v); err != nil {
			r.fail("DATABASE_URL", "is not a valid Postgres connection string")
		}
	}
	return v
}

// httpURL parses a required URL that has only a scheme and a host.
func (r *reader) httpURL(name string) *url.URL {
	v := r.required(name)
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || strings.TrimSuffix(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		r.fail(name, "must be an http or https address without a path, for example https://example.com")
		return nil
	}
	u.Path = ""
	return u
}

func (r *reader) publicURL() *url.URL {
	return r.httpURL("CMSY_PUBLIC_URL")
}

func (r *reader) s3Endpoint() (string, bool) {
	u := r.httpURL("S3_ENDPOINT")
	if u == nil {
		return "", false
	}
	return u.Host, u.Scheme == "https"
}

func (r *reader) secretKey() []byte {
	v := r.required("CMSY_SECRET_KEY")
	if v == "" {
		return nil
	}
	// Try hex first: a hex key of 64 characters is also valid base64.
	if key, err := hex.DecodeString(v); err == nil && len(key) == secretKeySize {
		return key
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding,
	} {
		if key, err := enc.DecodeString(v); err == nil && len(key) == secretKeySize {
			return key
		}
	}
	r.fail("CMSY_SECRET_KEY", "must be 32 bytes in base64 or hex, for example the output of: openssl rand -base64 32")
	return nil
}

// flag reads an optional true or false.
func (r *reader) flag(name string) bool {
	switch r.getenv(name) {
	case "", "false":
		return false
	case "true":
		return true
	}
	r.fail(name, "must be true or false")
	return false
}

func (r *reader) maxUpload() int64 {
	v := r.getenv("CMSY_MAX_UPLOAD_MB")
	if v == "" {
		return defaultMaxUploadMB * 1_000_000
	}
	mb, err := strconv.ParseInt(v, 10, 64)
	if err != nil || mb < 1 || mb > maxMaxUploadMB {
		r.fail("CMSY_MAX_UPLOAD_MB", "must be a number from 1 to 100000")
		return 0
	}
	return mb * 1_000_000
}

// trustedProxies reads a list of CIDRs or addresses, separated by commas.
func (r *reader) trustedProxies() []netip.Prefix {
	var prefixes []netip.Prefix
	for entry := range strings.SplitSeq(r.getenv("CMSY_TRUSTED_PROXIES"), ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if addr, addrErr := netip.ParseAddr(entry); addrErr == nil {
			prefix, err = addr.Prefix(addr.BitLen())
		}
		if err != nil {
			r.fail("CMSY_TRUSTED_PROXIES", "must be a list of networks, for example 127.0.0.1/32,10.0.0.0/8")
			return nil
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes
}

func (r *reader) listen() string {
	v := r.getenv("CMSY_LISTEN")
	if v == "" {
		return DefaultListen
	}
	_, port, err := net.SplitHostPort(v)
	if err == nil {
		_, err = strconv.ParseUint(port, 10, 16)
	}
	if err != nil {
		r.fail("CMSY_LISTEN", "must be host:port or :port")
	}
	return v
}
