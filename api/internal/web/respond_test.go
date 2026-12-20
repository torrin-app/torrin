package web

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteJSONKeepsAmpersands(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, 200, map[string]string{"signed_url": "https://x/y.nzb?expires=1&u=a&sig=b&usenet=1"})
	body := rec.Body.String()
	if strings.Contains(body, "\\u0026") {
		t.Errorf("ampersands must not be html-escaped, got %s", body)
	}
	if !strings.Contains(body, "expires=1&u=a&sig=b&usenet=1") {
		t.Errorf("signed url ampersands should be literal, got %s", body)
	}
}
