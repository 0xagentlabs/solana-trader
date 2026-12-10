package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type gatedBody struct {
	started chan struct{}
	release chan struct{}
	reader  io.Reader
}

func (b *gatedBody) Read(p []byte) (int, error) {
	select {
	case <-b.started:
	default:
		close(b.started)
		<-b.release
	}
	return b.reader.Read(p)
}
func (b *gatedBody) Close() error { return nil }

func insertTestKey(t *testing.T, a *App, key string) {
	t.Helper()
	hash := sha256.Sum256([]byte(key))
	_, err := a.db.Exec(`INSERT INTO users(user_id,wallet_id,address,key_hash) VALUES(?,?,?,?)`, "u", "wallet", "address", hex.EncodeToString(hash[:]))
	if err != nil {
		t.Fatal(err)
	}
}

func TestUnacceptedSignalRejectedAfterCredentialChange(t *testing.T) {
	for _, change := range []string{"revoke", "rotate", "rebind"} {
		t.Run(change, func(t *testing.T) {
			a, _ := testApp(t)
			key := "sk_live_test"
			insertTestKey(t, a, key)
			action := &fakeAction{}
			a.actions["jupiter.swap"] = action
			body := &gatedBody{make(chan struct{}), make(chan struct{}), strings.NewReader(`{"id":"one","type":"trade","action":"jupiter.swap","params":{"x":1}}`)}
			r := httptest.NewRequest("POST", "/api/signals", nil)
			r.Body = body
			r.Header.Set("Authorization", "Bearer "+key)
			rec := httptest.NewRecorder()
			done := make(chan struct{})
			go func() { a.Handler().ServeHTTP(rec, r); close(done) }()
			select {
			case <-body.started:
			case <-time.After(5 * time.Second):
				t.Fatal("handler did not start reading body")
			}
			switch change {
			case "revoke":
				w := httptest.NewRecorder()
				a.deleteKey(w, httptest.NewRequest("DELETE", "/api/keys", nil), "u")
				if w.Code != 200 {
					t.Fatalf("revoke: %d", w.Code)
				}
			case "rotate":
				w := httptest.NewRecorder()
				a.createKey(w, httptest.NewRequest("POST", "/api/keys", nil), "u")
				if w.Code != 201 {
					t.Fatalf("rotate: %d", w.Code)
				}
			case "rebind":
				if _, err := a.db.Exec(`UPDATE users SET wallet_id=?,address=?,key_hash=NULL,key_prefix=NULL WHERE user_id=?`, "new-wallet", "new-address", "u"); err != nil {
					t.Fatal(err)
				}
			}
			close(body.release)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("handler did not finish")
			}
			if rec.Code != 401 || action.calls != 0 {
				t.Fatalf("status=%d action calls=%d", rec.Code, action.calls)
			}
			var count int
			if err := a.db.QueryRow(`SELECT count(*) FROM signals`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("signals=%d err=%v", count, err)
			}
		})
	}
}

type gatedAction struct{ started, release chan struct{} }

func (g *gatedAction) Validate(json.RawMessage) error { return nil }
func (g *gatedAction) Execute(_ context.Context, _ Wallet, _ json.RawMessage, mark func(string) error) (string, bool, error) {
	close(g.started)
	<-g.release
	if err := mark("request"); err != nil {
		return "", false, err
	}
	return "signature", false, nil
}

func TestAcceptedSignalCanFinishAfterRevocation(t *testing.T) {
	a, _ := testApp(t)
	key := "sk_live_test"
	insertTestKey(t, a, key)
	action := &gatedAction{make(chan struct{}), make(chan struct{})}
	a.actions["jupiter.swap"] = action
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- req(a.Handler(), "POST", "/api/signals", key, `{"id":"one","type":"trade","action":"jupiter.swap","params":{"x":1}}`)
	}()
	select {
	case <-action.started:
	case <-time.After(5 * time.Second):
		t.Fatal("signal was not accepted")
	}
	w := httptest.NewRecorder()
	a.deleteKey(w, httptest.NewRequest("DELETE", "/api/keys", nil), "u")
	if w.Code != 200 {
		t.Fatalf("revoke: %d", w.Code)
	}
	close(action.release)
	select {
	case rec := <-done:
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"succeeded"`) {
			t.Fatal(rec.Code, rec.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("accepted signal did not finish")
	}
}

func TestDatabaseFileAndSidecarsPrivate(t *testing.T) {
	a, _ := testApp(t)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		path := a.cfg.DBPath + suffix
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", suffix, err)
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			t.Fatalf("%s mode=%v", suffix, info.Mode())
		}
	}
}

func TestExistingPrivateDatabaseReopens(t *testing.T) {
	a, _ := testApp(t)
	insertTestKey(t, a, "sk_live_test")
	cfg := a.cfg
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var address string
	if err = reopened.db.QueryRow(`SELECT address FROM users WHERE user_id=?`, "u").Scan(&address); err != nil || address != "address" {
		t.Fatalf("reopened address=%q err=%v", address, err)
	}
}

func TestRejectUnsafeDatabasePaths(t *testing.T) {
	dir := t.TempDir()
	unsafeFile := filepath.Join(dir, "insecure.db")
	if err := os.WriteFile(unsafeFile, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafeFile, 0644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.db")
	if err := os.Symlink(unsafeFile, link); err != nil {
		t.Fatal(err)
	}
	unsafeDir := filepath.Join(dir, "shared")
	if err := os.Mkdir(unsafeDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafeDir, 0777); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{unsafeFile, link, filepath.Join(unsafeDir, "test.db"), "file:secret.db?mode=memory", ":memory:"} {
		if err := prepareDatabase(path); err == nil {
			t.Errorf("accepted unsafe path %q", path)
		}
	}
	if contents, err := os.ReadFile(unsafeFile); err != nil || string(contents) != "preserve" {
		t.Fatalf("existing database modified: %q %v", contents, err)
	}
	secure := filepath.Join(dir, "secure.db")
	if err := os.WriteFile(secure, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secure+"-wal", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(secure+"-wal", 0644); err != nil {
		t.Fatal(err)
	}
	if err := prepareDatabase(secure); err == nil {
		t.Fatal("accepted insecure existing WAL")
	}
}
