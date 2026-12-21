package onefichier

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDirectLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file/info.cgi":
			w.Write([]byte(`{"filename":"La.Odisea.mkv","size":42}`))
		case "/download/get_token.cgi":
			w.Write([]byte(`{"status":"OK","url":"https://a-6.1fichier.com/dl/x"}`))
		}
	}))
	defer srv.Close()
	old := apiBase
	apiBase = srv.URL
	defer func() { apiBase = old }()

	name, dl, size, err := New("key").DirectLink(context.Background(), "https://1fichier.com/?abc", "")
	if err != nil {
		t.Fatal(err)
	}
	if name != "La.Odisea.mkv" || dl != "https://a-6.1fichier.com/dl/x" || size != 42 {
		t.Fatalf("got %q %q %d", name, dl, size)
	}
}

func TestDirectLinkNotAvailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"KO","message":"Resource not found"}`))
	}))
	defer srv.Close()
	old := apiBase
	apiBase = srv.URL
	defer func() { apiBase = old }()

	if _, _, _, err := New("key").DirectLink(context.Background(), "https://1fichier.com/?abc", ""); err != ErrNotAvailable {
		t.Fatalf("want ErrNotAvailable, got %v", err)
	}
}

func TestIsURL(t *testing.T) {
	if !IsURL("https://1fichier.com/?xyz") {
		t.Error("1fichier link should match")
	}
	if IsURL("https://rapidgator.net/file/abc") {
		t.Error("non-1fichier link must not match")
	}
}
