package clihome

import (
	"slices"
	"testing"
)

func TestExplicitLocale(t *testing.T) {
	t.Setenv("TZ", "America/Los_Angeles")
	t.Setenv("LANG", "en_US.UTF-8")
	t.Setenv("LC_ALL", "en_US.UTF-8")
	t.Setenv("LANGUAGE", "en_US:en")
	t.Setenv("HTTPS_PROXY", "sensitive")
	expected := []string{"TZ=America/Los_Angeles", "LC_ALL=en_US.UTF-8", "LANGUAGE=en_US:en"}
	if !slices.Equal(Locale(nil), expected) {
		t.Fatal("locale was not applied")
	}
	t.Setenv("TZ", ":/tmp/other")
	if len(Locale(nil)) != 0 {
		t.Fatal("inherited arbitrary timezone path")
	}
}
