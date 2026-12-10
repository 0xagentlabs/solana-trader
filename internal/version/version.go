package version

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// Set with -ldflags by the release build. Development builds stay offline.
var Version = "dev"
var Commit = "unknown"
var BuildDate = "unknown"
var Repository = ""

var repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

type Result struct {
	Current string
	Latest  string
	URL     string
	Newer   bool
}

// Check uses the GitHub releases API; token is optional for private repositories.
func Check(ctx context.Context, client *http.Client, repo, current, token string) (Result, error) {
	result := Result{Current: current}
	if !repositoryPattern.MatchString(repo) {
		return result, fmt.Errorf("invalid GitHub repository (expected owner/repo)")
	}
	parts := strings.Split(repo, "/")
	if parts[0] == "." || parts[0] == ".." || parts[1] == "." || parts[1] == ".." {
		return result, fmt.Errorf("invalid GitHub repository (expected owner/repo)")
	}
	if !semver.IsValid(current) {
		return result, fmt.Errorf("current version is not a semantic version")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return result, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "signal-desk/"+current)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		return result, fmt.Errorf("GitHub request failed: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return result, fmt.Errorf("GitHub returned HTTP %d", res.StatusCode)
	}
	var release struct {
		Tag string `json:"tag_name"`
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&release); err != nil {
		return result, fmt.Errorf("invalid GitHub response: %w", err)
	}
	if !semver.IsValid(release.Tag) {
		return result, fmt.Errorf("latest release is not a semantic version")
	}
	result.Latest = release.Tag
	result.URL = "https://github.com/" + repo + "/releases/latest"
	result.Newer = semver.Compare(release.Tag, current) > 0
	return result, nil
}

func Client() *http.Client {
	return &http.Client{
		Timeout: 3 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 || req.URL.Scheme != "https" || req.URL.Host != "api.github.com" {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}
