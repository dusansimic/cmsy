package db

import (
	"strings"
	"testing"
)

func TestCheckVersion(t *testing.T) {
	for _, num := range []int{180000, 180004, 190000} {
		if err := checkVersion(num); err != nil {
			t.Errorf("checkVersion(%d) = %v", num, err)
		}
	}
	err := checkVersion(170006)
	if err == nil {
		t.Fatal("Postgres 17 was accepted")
	}
	if !strings.Contains(err.Error(), "Postgres 17.6") || !strings.Contains(err.Error(), "18 or later") {
		t.Errorf("message is not clear: %v", err)
	}
}
