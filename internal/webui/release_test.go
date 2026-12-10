//go:build release

package webui

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestReleaseBundleIncludesFrontend(t *testing.T) {
	h, err := Handler()
	if err != nil || h == nil {
		t.Fatalf("embedded frontend: %v", err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<div id=\"root\">") {
		t.Fatalf("unexpected embedded index (status %d)", rec.Code)
	}
	asset := regexp.MustCompile(`src="(/assets/[^"]+\.js)"`).FindStringSubmatch(rec.Body.String())
	if len(asset) != 2 {
		t.Fatal("embedded index does not reference a JavaScript asset")
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", asset[1], nil))
	if rec.Code != 200 || rec.Body.Len() == 0 {
		t.Fatalf("embedded JavaScript asset status %d, length %d", rec.Code, rec.Body.Len())
	}
}
