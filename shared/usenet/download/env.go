package download

import (
	"os"
	"strconv"
)

// CredentialsFromEnv reads the usenet providers from the environment in order:
// USENET_* (primary), USENET_FALLBACK_* (second), then USENET_3_*, USENET_4_*,
// ... for any further providers. Per-article fetches try them in this order, so
// the first is the workhorse and the rest fill gaps a provider is missing.
func CredentialsFromEnv() []Credentials {
	var list []Credentials
	add := func(prefix string) {
		host := os.Getenv(prefix + "HOST")
		if host == "" {
			return
		}
		list = append(list, Credentials{
			Host:     host,
			Port:     envInt(prefix+"PORT", 563),
			Username: os.Getenv(prefix + "USER"),
			Password: os.Getenv(prefix + "PASS"),
			SSL:      os.Getenv(prefix+"SSL") != "false",
			MaxConns: envInt(prefix+"MAXCONNS", 20),
		})
	}
	add("USENET_")
	add("USENET_FALLBACK_")
	for n := 3; ; n++ {
		prefix := "USENET_" + strconv.Itoa(n) + "_"
		if os.Getenv(prefix+"HOST") == "" {
			break
		}
		add(prefix)
	}
	return list
}

// VerifySamplePoints is how many evenly-spread articles (always including the
// header) VerifyPlayable body-fetches to confirm a release plays. 0 disables the
// check. Tunable via USENET_VERIFY_POINTS.
func VerifySamplePoints() int {
	return envInt("USENET_VERIFY_POINTS", 3)
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return v
	}
	return def
}
