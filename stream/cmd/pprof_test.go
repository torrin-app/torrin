package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPprofHandlersRegistered(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/heap", nil)
	w := httptest.NewRecorder()
	http.DefaultServeMux.ServeHTTP(w, req)
	if w.Code == http.StatusNotFound {
		t.Fatal("pprof handlers not registered on DefaultServeMux")
	}
}

func TestStartPprofNoopWithoutAddr(t *testing.T) {
	t.Setenv("PPROF_ADDR", "")
	startPprof() // must return immediately without starting a listener
}
