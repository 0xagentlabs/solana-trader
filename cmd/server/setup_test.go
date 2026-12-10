package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joho/godotenv"
)

func TestSaveSetupValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	original := "# preserve comments\nPRIVY_APP_ID=\nOTHER='keep $literal'\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"PRIVY_APP_ID": "app-id", "PRIVY_APP_SECRET": `value$literal\ntext`, "PRIVY_VERIFICATION_KEY": "header\nbody\nfooter"}
	if err := saveSetupValues(path, values); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), original) {
		t.Fatal("existing content not preserved")
	}
	m, err := godotenv.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if m["PRIVY_APP_ID"] != "app-id" || m["PRIVY_APP_SECRET"] != values["PRIVY_APP_SECRET"] || m["PRIVY_VERIFICATION_KEY"] != `header\nbody\nfooter` || m["OTHER"] != "keep $literal" {
		t.Fatal("saved values did not round-trip")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
}

func TestSaveSetupValuesRejectsUnsafePathsAndValues(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("unchanged\n"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, ".env")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := saveSetupValues(link, map[string]string{"KEY": "value"}); err == nil {
		t.Fatal("symlink accepted")
	}
	if err := saveSetupValues(target, map[string]string{"KEY": "bad'quote"}); err == nil {
		t.Fatal("unsupported value accepted")
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "unchanged\n" {
		t.Fatal("file changed on failure")
	}
}

func TestValidateSetupValue(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		key, value string
		valid      bool
	}{
		{"PRIVY_VERIFICATION_KEY", string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})), true},
		{"PRIVY_VERIFICATION_KEY", "bad", false},
		{"PRIVY_AUTHORIZATION_KEY", "wallet-auth:" + base64.StdEncoding.EncodeToString(private), true},
		{"PRIVY_AUTHORIZATION_KEY", "bad", false},
		{"MAX_INPUT_AMOUNT", "10000000", true},
		{"MAX_INPUT_AMOUNT", "0", false},
		{"PRIVY_APP_ID", "", false},
	} {
		if valid := validateSetupValue(tc.key, tc.value) == nil; valid != tc.valid {
			t.Errorf("%s valid=%v, want %v", tc.key, valid, tc.valid)
		}
	}
}

func TestSetupWithoutTerminal(t *testing.T) {
	for _, field := range requiredSetupFields {
		t.Setenv(field.key, "configured")
	}
	t.Setenv("PRIVY_SIGNER_ID", "")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	var out bytes.Buffer
	err = setupIfNeeded(r, &out)
	if err == nil || !strings.Contains(err.Error(), "PRIVY_SIGNER_ID") {
		t.Fatalf("expected missing signer error, got %v", err)
	}
	t.Setenv("PRIVY_SIGNER_ID", "signer")
	if err := setupIfNeeded(r, &out); err != nil {
		t.Fatal(err)
	}
}
