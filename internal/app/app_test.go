package app

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
	"github.com/golang-jwt/jwt/v5"
)

func testApp(t *testing.T) (*App, *ecdsa.PrivateKey) {
	t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	pub, e := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if e != nil {
		t.Fatal(e)
	}
	priv, e := x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		t.Fatal(e)
	}
	a, e := New(Config{AppID: "app", AppSecret: "secret", SignerID: "signer", PolicyID: "policy", VerificationKey: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})), AuthorizationKey: base64.StdEncoding.EncodeToString(priv), DBPath: filepath.Join(t.TempDir(), "test.db"), MaxAmount: "1000000000"})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { a.Close() })
	return a, key
}

type fakeAction struct {
	calls     int
	uncertain bool
}

func (f *fakeAction) Validate(json.RawMessage) error { return nil }
func (f *fakeAction) Execute(_ context.Context, _ Wallet, _ json.RawMessage, mark func(string) error) (string, bool, error) {
	f.calls++
	if err := mark("request-1"); err != nil {
		return "", false, err
	}
	if f.uncertain {
		return "", true, io.ErrUnexpectedEOF
	}
	return "chain-signature", false, nil
}
func req(handler http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}
func TestSignalIdempotencyAndUncertainLock(t *testing.T) {
	a, key := testApp(t)
	apiKey := "sk_live_test"
	hash := sha256.Sum256([]byte(apiKey))
	_, e := a.db.Exec(`INSERT INTO users(user_id,wallet_id,address,key_hash) VALUES(?,?,?,?)`, "did:privy:u", "wallet", "address", hex.EncodeToString(hash[:]))
	if e != nil {
		t.Fatal(e)
	}
	fake := &fakeAction{uncertain: true}
	a.actions["jupiter.swap"] = fake
	h := a.Handler()
	body := `{"id":"one","type":"trade","action":"jupiter.swap","params":{"x":1}}`
	first := req(h, "POST", "/api/signals", apiKey, body)
	if first.Code != 200 || !strings.Contains(first.Body.String(), `"status":"unknown"`) {
		t.Fatal(first.Code, first.Body.String())
	}
	second := req(h, "POST", "/api/signals", apiKey, body)
	if second.Code != 200 || fake.calls != 1 {
		t.Fatal(second.Code, fake.calls)
	}
	conflict := req(h, "POST", "/api/signals", apiKey, strings.Replace(body, `"x":1`, `"x":2`, 1))
	if conflict.Code != 409 {
		t.Fatal(conflict.Code)
	}
	blocked := req(h, "POST", "/api/signals", apiKey, strings.Replace(body, `"one"`, `"two"`, 1))
	if blocked.Code != 409 || fake.calls != 1 {
		t.Fatal(blocked.Code, fake.calls)
	}
	claims := jwt.RegisteredClaims{Subject: "did:privy:u", Issuer: "privy.io", Audience: jwt.ClaimStrings{"app"}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}
	token, e := jwt.NewWithClaims(jwt.SigningMethodES256, claims).SignedString(key)
	if e != nil {
		t.Fatal(e)
	}
	resolved := req(h, "POST", "/api/signals/one/resolve", token, `{"note":"verified on chain as expired"}`)
	if resolved.Code != 200 {
		t.Fatal(resolved.Code, resolved.Body.String())
	}
	fake.uncertain = false
	next := req(h, "POST", "/api/signals", apiKey, strings.Replace(body, `"one"`, `"two"`, 1))
	if next.Code != 200 || fake.calls != 2 || !strings.Contains(next.Body.String(), `"status":"succeeded"`) {
		t.Fatal(next.Code, next.Body.String(), fake.calls)
	}
}
func TestSwapValidation(t *testing.T) {
	a, _ := testApp(t)
	s := &Swap{a}
	good := `{"input_mint":"So11111111111111111111111111111111111111112","output_mint":"EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v","amount":"10000000","slippage_bps":50}`
	if e := s.Validate([]byte(good)); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{strings.Replace(good, `"10000000"`, `"0"`, 1), strings.Replace(good, `"10000000"`, `"1000000001"`, 1), strings.Replace(good, `50`, `501`, 1), strings.Replace(good, `So11111111111111111111111111111111111111112`, `bad`, 1)} {
		if e := s.Validate([]byte(bad)); e == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestPrivyAuthorizationSignature(t *testing.T) {
	a, key := testApp(t)
	a.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		body, e := io.ReadAll(r.Body)
		if e != nil {
			t.Fatal(e)
		}
		var v any
		if e = json.Unmarshal(body, &v); e != nil {
			t.Fatal(e)
		}
		payload, _ := json.Marshal(map[string]any{"version": 1, "method": "POST", "url": r.URL.String(), "body": v, "headers": map[string]string{"privy-app-id": "app"}})
		canonical, e := jsoncanonicalizer.Transform(payload)
		if e != nil {
			t.Fatal(e)
		}
		digest := sha256.Sum256(canonical)
		sig, e := base64.StdEncoding.DecodeString(r.Header.Get("privy-authorization-signature"))
		if e != nil || !ecdsa.VerifyASN1(&key.PublicKey, digest[:], sig) {
			t.Fatal("bad Privy authorization signature")
		}
		u, p, ok := r.BasicAuth()
		if !ok || u != "app" || p != "secret" {
			t.Fatal("bad Basic auth")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewBufferString(`{"data":{"signed_transaction":"signed"}}`))}, nil
	})
	signed, e := a.sign(context.Background(), "wallet-id", "transaction")
	if e != nil || signed != "signed" {
		t.Fatal(signed, e)
	}
}

func TestJupiterSwapPipeline(t *testing.T) {
	a, _ := testApp(t)
	calls := []string{}
	a.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.Host+r.URL.Path)
		var result string
		switch {
		case r.URL.Host == "api.jup.ag" && strings.HasSuffix(r.URL.Path, "/order"):
			if r.URL.Query().Get("taker") != "wallet-address" || r.URL.Query().Get("slippageBps") != "50" {
				t.Fatal("wrong order query", r.URL.RawQuery)
			}
			result = `{"transaction":"base64-transaction","requestId":"order-1"}`
		case r.URL.Host == "api.privy.io":
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), `"method":"signTransaction"`) {
				t.Fatal(string(b))
			}
			result = `{"data":{"signed_transaction":"signed-base64"}}`
		case r.URL.Host == "api.jup.ag" && strings.HasSuffix(r.URL.Path, "/execute"):
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), `"signedTransaction":"signed-base64"`) || !strings.Contains(string(b), `"requestId":"order-1"`) {
				t.Fatal(string(b))
			}
			result = `{"status":"Success","signature":"tx-signature"}`
		default:
			t.Fatal("unexpected request", r.URL)
			return nil, nil
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(result))}, nil
	})
	raw := json.RawMessage(`{"input_mint":"So11111111111111111111111111111111111111112","output_mint":"EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v","amount":"10000000","slippage_bps":50}`)
	marked := false
	sig, uncertain, err := (&Swap{a}).Execute(context.Background(), Wallet{ID: "wallet-id", Address: "wallet-address"}, raw, func(id string) error {
		if id != "order-1" {
			t.Fatal(id)
		}
		marked = true
		return nil
	})
	if err != nil || uncertain || sig != "tx-signature" || !marked || len(calls) != 3 {
		t.Fatal(sig, uncertain, err, calls)
	}
}
