package download

import "testing"

func TestCredentialsFromEnv(t *testing.T) {
	t.Setenv("USENET_HOST", "news.newshosting.com")
	t.Setenv("USENET_PORT", "563")
	t.Setenv("USENET_USER", "nh")
	t.Setenv("USENET_MAXCONNS", "30")
	t.Setenv("USENET_FALLBACK_HOST", "news.usenetexpress.com")
	t.Setenv("USENET_FALLBACK_MAXCONNS", "20")
	t.Setenv("USENET_3_HOST", "news.eweka.nl")
	t.Setenv("USENET_3_MAXCONNS", "4")

	c := CredentialsFromEnv()
	if len(c) != 3 {
		t.Fatalf("want 3 providers in order, got %d: %+v", len(c), c)
	}
	if c[0].Host != "news.newshosting.com" || c[0].MaxConns != 30 || c[0].Port != 563 || !c[0].SSL {
		t.Errorf("primary = %+v", c[0])
	}
	if c[1].Host != "news.usenetexpress.com" || c[1].MaxConns != 20 {
		t.Errorf("fallback = %+v", c[1])
	}
	if c[2].Host != "news.eweka.nl" || c[2].MaxConns != 4 {
		t.Errorf("third = %+v", c[2])
	}
}

func TestCredentialsFromEnvNoHost(t *testing.T) {
	t.Setenv("USENET_HOST", "")
	t.Setenv("USENET_FALLBACK_HOST", "")
	if c := CredentialsFromEnv(); len(c) != 0 {
		t.Errorf("no hosts set should yield 0 providers, got %d", len(c))
	}
}
