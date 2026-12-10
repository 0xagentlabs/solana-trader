package main

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadEnv(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := loadEnv(); err != nil {
		t.Fatalf("missing .env: %v", err)
	}
	t.Setenv("TEST_ENV_EXISTING", "from environment")
	t.Setenv("TEST_ENV_NEW", "")
	if err := os.Unsetenv("TEST_ENV_NEW"); err != nil {
		t.Fatal(err)
	}
	contents := "TEST_ENV_EXISTING=from-file\nTEST_ENV_NEW='line1\\nline2'\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if err := loadEnv(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("TEST_ENV_EXISTING"); got != "from environment" {
		t.Fatalf("environment precedence: %q", got)
	}
	if got := os.Getenv("TEST_ENV_NEW"); got != `line1\nline2` {
		t.Fatalf("quoted value: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("not a valid line\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := loadEnv(); err == nil || err.Error() != "invalid dotenv format" {
		t.Fatalf("expected malformed .env error, got %v", err)
	}
}

func TestRequestBodyReadDeadline(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s := newHTTPServer("", handler)
	if s.ReadTimeout <= 0 {
		t.Fatal("missing request read timeout")
	}
	s.ReadTimeout = 150 * time.Millisecond
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	go s.Serve(ln)

	response, err := http.Get("http://" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatal(response.StatusCode)
	}

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err = conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err = fmt.Fprintf(conn, "POST / HTTP/1.1\r\nHost: localhost\r\nContent-Length: 10\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	// The server must stop waiting for the incomplete body; it can either send
	// the rejection or close the connection after its read deadline.
	_, err = bufio.NewReader(conn).ReadByte()
	if nerr, ok := err.(net.Error); ok && nerr.Timeout() {
		t.Fatal("server did not release slow request before client deadline")
	}
}
