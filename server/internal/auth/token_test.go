package auth

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"testing"
)

func TestToken(t *testing.T) {
	token, hash := NewToken()
	other, _ := NewToken()
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(b) != 32 || token == other {
		t.Errorf("token = %q, other = %q, %v", token, other, err)
	}
	if len(hash) != 32 || !bytes.Equal(hash, HashToken(token)) || bytes.Equal(hash, HashToken(other)) {
		t.Errorf("hash = %x", hash)
	}
}

func TestLinkHasTheTokenInTheFragment(t *testing.T) {
	public := &url.URL{Scheme: "https", Host: "cms.example.com"}
	link := Link(public, "/t/bakery/invite", "secret")
	if link != "https://cms.example.com/t/bakery/invite#secret" {
		t.Errorf("link = %q", link)
	}
}
