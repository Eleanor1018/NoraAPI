package clihome

import "os"

// Locale adds only the explicitly configured California container profile.
// Never inherit arbitrary timezone paths, locale overrides or proxy settings.
func Locale(env []string) []string {
	if os.Getenv("TZ") == "America/Los_Angeles" && os.Getenv("LANG") == "en_US.UTF-8" && os.Getenv("LC_ALL") == "en_US.UTF-8" && os.Getenv("LANGUAGE") == "en_US:en" {
		return append(env, "TZ=America/Los_Angeles", "LC_ALL=en_US.UTF-8", "LANGUAGE=en_US:en")
	}
	return env
}
