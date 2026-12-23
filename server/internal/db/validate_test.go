package db

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSchemaName(t *testing.T) {
	if got, err := schemaName("k3f9x2abcd"); err != nil || got != "t_k3f9x2abcd" {
		t.Errorf("schemaName = %q, %v", got, err)
	}
	for _, key := range []string{
		"", "short", "k3f9x2abcde", "K3F9X2ABCD", "k3f9x2abc_", `k3f9x2ab";`, "k3f9x2abcd\n", "čćžšđčćžšđ",
	} {
		if got, err := schemaName(key); err == nil {
			t.Errorf("schemaName(%q) = %q", key, got)
		}
	}
}

func TestNewTenantChecks(t *testing.T) {
	good := []NewTenant{
		{Slug: "bakery", Name: "Bakery", DefaultLocale: "en"},
		{Slug: "a", Name: "A", DefaultLocale: "sr-Latn"},
		{Slug: "bakery-2-novi-sad", Name: "Пекара", DefaultLocale: "sr-Latn-RS"},
		{Slug: strings.Repeat("a", 63), Name: strings.Repeat("š", 200), DefaultLocale: "de-CH-1901"},
		{Slug: "42", Name: "x", DefaultLocale: "es-419"},
		{Slug: "x", Name: "x", DefaultLocale: "fil", DefaultLocaleName: strings.Repeat("š", 100)},
	}
	for _, in := range good {
		if err := in.validate(); err != nil {
			t.Errorf("%+v: %v", in, err)
		}
	}

	change := func(edit func(*NewTenant)) NewTenant {
		in := NewTenant{Slug: "bakery", Name: "Bakery", DefaultLocale: "en"}
		edit(&in)
		return in
	}
	var bad []NewTenant
	for _, slug := range []string{
		"", "Bakery", "bakery_1", "-bakery", "bakery-", "ba--kery", "ba kery", "bakery\n", "pekara-š", strings.Repeat("a", 64),
	} {
		bad = append(bad, change(func(in *NewTenant) { in.Slug = slug }))
	}
	for _, name := range []string{"", "  \t\n", "a\x00b", "a\xffb", strings.Repeat("a", 201)} {
		bad = append(bad, change(func(in *NewTenant) { in.Name = name }))
	}
	for _, locale := range []string{
		"", "e", "EN", "en_US", "en-us", "sr-latn", "english", "en-", "en-USA", "x-private", "en-u-ca-buddhist",
	} {
		bad = append(bad, change(func(in *NewTenant) { in.DefaultLocale = locale }))
	}
	for _, in := range bad {
		if err := in.validate(); !errors.Is(err, ErrInvalidTenant) {
			t.Errorf("%+v: %v", in, err)
		}
	}
}

func TestTenantMigrationVersion(t *testing.T) {
	d := &DB{}
	if err := d.setTenantMigrations(fstest.MapFS{"00002_b.sql": {}, "00010_c.sql": {}, "00001_a.sql": {}}); err != nil {
		t.Fatal(err)
	}
	if d.tenantVersion != 10 {
		t.Errorf("newest version = %d", d.tenantVersion)
	}
	if err := d.setTenantMigrations(fstest.MapFS{}); err == nil {
		t.Error("an empty set was accepted")
	}
}
