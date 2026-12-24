package config

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

var testKey = bytes.Repeat([]byte{0xab}, 32)

func valid() map[string]string {
	return map[string]string{
		"DATABASE_URL":    "postgres://cmsy:pw@localhost:5432/cmsy",
		"CMSY_PUBLIC_URL": "https://cms.example.com/",
		"CMSY_SECRET_KEY": base64.StdEncoding.EncodeToString(testKey),
		"S3_ENDPOINT":     "http://s3:7070",
		"S3_BUCKET":       "cmsy",
		"S3_ACCESS_KEY":   "key",
		"S3_SECRET_KEY":   "secret",
	}
}

func getenv(m map[string]string) func(string) string {
	return func(name string) string { return m[name] }
}

func TestLoad(t *testing.T) {
	cfg, err := Load(getenv(valid()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != ":8080" {
		t.Errorf("Listen = %q", cfg.Listen)
	}
	if got := cfg.PublicURL.String(); got != "https://cms.example.com" {
		t.Errorf("PublicURL = %q", got)
	}
	if cfg.S3.Endpoint != "s3:7070" || cfg.S3.Secure || cfg.S3.Region != "" {
		t.Errorf("S3 = %q secure=%v region=%q", cfg.S3.Endpoint, cfg.S3.Secure, cfg.S3.Region)
	}
	if !bytes.Equal(cfg.SecretKey, testKey) {
		t.Error("SecretKey was not decoded")
	}
}

func TestSecretKeyEncodings(t *testing.T) {
	tests := map[string]struct {
		value string
		ok    bool
	}{
		"hex":            {hex.EncodeToString(testKey), true},
		"base64":         {base64.StdEncoding.EncodeToString(testKey), true},
		"base64 no pad":  {base64.RawStdEncoding.EncodeToString(testKey), true},
		"base64 url":     {base64.URLEncoding.EncodeToString(testKey), true},
		"too short":      {base64.StdEncoding.EncodeToString(testKey[:16]), false},
		"too long":       {hex.EncodeToString(append(testKey, 1)), false},
		"not an encoded": {"correct horse battery staple", false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			env := valid()
			env["CMSY_SECRET_KEY"] = tt.value
			cfg, err := Load(getenv(env))
			if (err == nil) != tt.ok {
				t.Fatalf("err = %v, want ok = %v", err, tt.ok)
			}
			if tt.ok && !bytes.Equal(cfg.SecretKey, testKey) {
				t.Error("SecretKey was not decoded")
			}
		})
	}
}

func TestLoadReportsAllProblems(t *testing.T) {
	_, err := Load(getenv(map[string]string{"CMSY_LISTEN": "8080"}))
	if err == nil {
		t.Fatal("want an error")
	}
	for _, name := range []string{
		"DATABASE_URL", "CMSY_PUBLIC_URL", "CMSY_SECRET_KEY", "CMSY_LISTEN",
		"S3_ENDPOINT", "S3_BUCKET", "S3_ACCESS_KEY", "S3_SECRET_KEY",
	} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
	if strings.Contains(err.Error(), "S3_REGION") {
		t.Errorf("S3_REGION is optional: %v", err)
	}
}

func TestLoadDoesNotShowValues(t *testing.T) {
	env := valid()
	env["DATABASE_URL"] = "postgres://cmsy:hunter2@[broken"
	env["CMSY_PUBLIC_URL"] = "https://user:hunter2@example.com"
	env["CMSY_SECRET_KEY"] = "hunter2"
	env["S3_ENDPOINT"] = "http://hunter2@s3/path"
	_, err := Load(getenv(env))
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error contains a secret: %v", err)
	}
}

func TestBadURLs(t *testing.T) {
	for _, value := range []string{"cms.example.com", "ftp://example.com", "https://example.com/cms", "https://example.com?x=1", "https://"} {
		env := valid()
		env["CMSY_PUBLIC_URL"] = value
		if _, err := Load(getenv(env)); err == nil {
			t.Errorf("%q was accepted", value)
		}
	}
}

func TestLoadDatabaseURL(t *testing.T) {
	got, err := LoadDatabaseURL(getenv(map[string]string{"DATABASE_URL": "postgres://localhost/cmsy"}))
	if err != nil || got != "postgres://localhost/cmsy" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := LoadDatabaseURL(getenv(nil)); err == nil {
		t.Fatal("want an error")
	}
}

func TestTrustedProxies(t *testing.T) {
	env := valid()
	env["CMSY_TRUSTED_PROXIES"] = " 10.0.0.0/8, 127.0.0.1 ,::1,"
	cfg, err := Load(getenv(env))
	if err != nil {
		t.Fatal(err)
	}
	want := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("127.0.0.1/32"),
		netip.MustParsePrefix("::1/128"),
	}
	if !slices.Equal(cfg.TrustedProxies, want) {
		t.Errorf("proxies = %v", cfg.TrustedProxies)
	}

	for _, value := range []string{"10.0.0.0/33", "proxy.example.com", "10.0.0.1:80"} {
		env["CMSY_TRUSTED_PROXIES"] = value
		if _, err := Load(getenv(env)); err == nil {
			t.Errorf("%q was accepted", value)
		}
	}
}

func TestLoadAdmin(t *testing.T) {
	cfg, err := LoadAdmin(getenv(map[string]string{
		"DATABASE_URL":    "postgres://localhost/cmsy",
		"CMSY_PUBLIC_URL": "https://cms.example.com",
	}))
	if err != nil || cfg.PublicURL.Host != "cms.example.com" {
		t.Fatalf("got %+v, %v", cfg, err)
	}
	if _, err := LoadAdmin(getenv(nil)); err == nil {
		t.Error("missing settings were accepted")
	}
}

func TestMaxUpload(t *testing.T) {
	env := valid()
	cfg, err := Load(getenv(env))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxUpload != 100_000_000 {
		t.Errorf("default = %d", cfg.MaxUpload)
	}
	env["CMSY_MAX_UPLOAD_MB"] = "5"
	if cfg, err = Load(getenv(env)); err != nil || cfg.MaxUpload != 5_000_000 {
		t.Errorf("limit = %d, %v", cfg.MaxUpload, err)
	}
	for _, value := range []string{"0", "-1", "1.5", "100001", "10MB", "99999999999999999999"} {
		env["CMSY_MAX_UPLOAD_MB"] = value
		if _, err := Load(getenv(env)); err == nil {
			t.Errorf("%q was accepted", value)
		}
	}
}

func TestWebhookAllowPrivate(t *testing.T) {
	for value, want := range map[string]bool{"": false, "false": false, "true": true} {
		env := valid()
		env["CMSY_WEBHOOK_ALLOW_PRIVATE"] = value
		cfg, err := Load(getenv(env))
		if err != nil || cfg.WebhookAllowPrivate != want {
			t.Errorf("%q: %v, %v, want %v", value, cfg.WebhookAllowPrivate, err, want)
		}
	}
	env := valid()
	env["CMSY_WEBHOOK_ALLOW_PRIVATE"] = "yes"
	if _, err := Load(getenv(env)); err == nil || !strings.Contains(err.Error(), "CMSY_WEBHOOK_ALLOW_PRIVATE") {
		t.Errorf("a wrong value: %v", err)
	}
}
