package db

import (
	"maps"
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

func TestAppPoolSize(t *testing.T) {
	const url = "postgres://cmsy@localhost/cmsy"
	for _, test := range []struct {
		url        string
		size, want int32
	}{
		{url, 4, 10},
		{url, 32, 32},
		{url + "?pool_max_conns=3", 3, 3},
		{"host=localhost user=cmsy pool_max_conns=3", 3, 3},
	} {
		if got := appConns(test.url, test.size); got != test.want {
			t.Errorf("appConns(%q, %d) = %d, want %d", test.url, test.size, got, test.want)
		}
	}
}

func TestSetDefaults(t *testing.T) {
	params := map[string]string{"jit": "on"}
	setDefaults(params)
	want := map[string]string{"jit": "on", "max_parallel_workers_per_gather": "0"}
	if !maps.Equal(params, want) {
		t.Errorf("got %v, want %v", params, want)
	}
}
