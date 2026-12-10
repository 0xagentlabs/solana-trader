package webui

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
)

// Handler serves the embedded release UI, or returns nil for development builds.
func Handler() (http.Handler, error) {
	if len(bundle) == 0 {
		return nil, nil
	}
	z, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		return nil, fmt.Errorf("invalid embedded frontend: %w", err)
	}
	return http.FileServer(http.FS(z)), nil
}
