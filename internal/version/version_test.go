package version

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestCheck(t *testing.T) {
	for _, test := range []struct {
		name, current, latest string
		newer                 bool
	}{
		{"new release", "v1.2.3", "v1.3.0", true},
		{"same release", "v1.3.0", "v1.3.0", false},
		{"local newer", "v2.0.0", "v1.9.9", false},
		{"prerelease to stable", "v1.2.3-rc.1", "v1.2.3", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != "https://api.github.com/repos/owner/repo/releases/latest" || r.Header.Get("Authorization") != "" {
					t.Fatalf("unexpected request: %s", r.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"tag_name":"` + test.latest + `"}`)), Header: make(http.Header)}, nil
			})}
			result, err := Check(context.Background(), client, "owner/repo", test.current, "")
			if err != nil || result.Newer != test.newer || result.Latest != test.latest || result.URL != "https://github.com/owner/repo/releases/latest" {
				t.Fatalf("%+v %v", result, err)
			}
		})
	}
}
func TestCheckRejectsInvalidData(t *testing.T) {
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"tag_name":"not-a-version"}`)), Header: make(http.Header)}, nil
	})}
	for _, repo := range []string{"https://evil.example/a", "owner/../repo", "owner/..", "owner/repo?x=1"} {
		if _, err := Check(context.Background(), client, repo, "v1.0.0", ""); err == nil {
			t.Fatalf("accepted %q", repo)
		}
	}
	if _, err := Check(context.Background(), client, "owner/repo", "dev", ""); err == nil {
		t.Fatal("accepted development version")
	}
	if _, err := Check(context.Background(), client, "owner/repo", "v1.0.0", ""); err == nil {
		t.Fatal("accepted invalid release tag")
	}
	client.Transport = transport(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	if _, err := Check(context.Background(), client, "owner/repo", "v1.0.0", ""); err == nil {
		t.Fatal("expected network failure")
	}
}

func TestPrivateRepositoryTokenAndRedirect(t *testing.T) {
	client := Client()
	calls := 0
	client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatal("missing token")
		}
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://evil.example/steal"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	if _, err := Check(context.Background(), client, "owner/repo", "v1.0.0", "test-token"); err == nil {
		t.Fatal("expected redirect rejection")
	}
	if calls != 1 {
		t.Fatalf("redirect sent token to another host; calls=%d", calls)
	}
}
