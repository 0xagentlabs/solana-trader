package webui

import (
	"archive/zip"
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerServesBundledFrontend(t *testing.T) {
	original := bundle
	defer func() { bundle = original }()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.Create("index.html")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte("<h1>Signal Desk</h1>"))
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	bundle = buf.Bytes()
	h, err := Handler()
	if err != nil || h == nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Signal Desk") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	bundle = []byte("invalid")
	if _, err = Handler(); err == nil {
		t.Fatal("accepted corrupt bundle")
	}
}
