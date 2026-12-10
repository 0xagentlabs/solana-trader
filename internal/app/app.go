package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
	"github.com/golang-jwt/jwt/v5"
	_ "modernc.org/sqlite"
)

type Config struct{ AppID, AppSecret, VerificationKey, AuthorizationKey, SignerID, PolicyID, JupiterKey, DBPath, MaxAmount string }
type App struct {
	cfg        Config
	db         *sql.DB
	publicKey  *ecdsa.PublicKey
	privateKey *ecdsa.PrivateKey
	client     *http.Client
	actions    map[string]Action
}
type Wallet struct {
	ID      string `json:"id"`
	Address string `json:"address"`
}
type Signal struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Action string          `json:"action"`
	Params json.RawMessage `json:"params"`
}
type Record struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Action    string `json:"action"`
	Status    string `json:"status"`
	Signature string `json:"signature,omitempty"`
	Error     string `json:"error,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	CreatedAt string `json:"created_at"`
}
type Action interface {
	Validate(json.RawMessage) error
	Execute(context.Context, Wallet, json.RawMessage, func(string) error) (string, bool, error)
}

func New(c Config) (*App, error) {
	if c.AppID == "" || c.AppSecret == "" || c.VerificationKey == "" || c.AuthorizationKey == "" || c.SignerID == "" || c.PolicyID == "" || c.MaxAmount == "" {
		return nil, errors.New("PRIVY_APP_ID, PRIVY_APP_SECRET, PRIVY_VERIFICATION_KEY, PRIVY_AUTHORIZATION_KEY, PRIVY_SIGNER_ID, PRIVY_POLICY_ID and MAX_INPUT_AMOUNT are required")
	}
	max, ok := new(big.Int).SetString(c.MaxAmount, 10)
	if !ok || max.Sign() <= 0 {
		return nil, errors.New("MAX_INPUT_AMOUNT must be a positive integer")
	}
	pub, e := jwt.ParseECPublicKeyFromPEM([]byte(strings.ReplaceAll(c.VerificationKey, `\n`, "\n")))
	if e != nil {
		return nil, fmt.Errorf("verification key: %w", e)
	}
	raw := strings.TrimPrefix(c.AuthorizationKey, "wallet-auth:")
	var der []byte
	if b, _ := pem.Decode([]byte(strings.ReplaceAll(raw, `\n`, "\n"))); b != nil {
		der = b.Bytes
	} else {
		der, e = base64.StdEncoding.DecodeString(raw)
		if e != nil {
			return nil, fmt.Errorf("authorization key: %w", e)
		}
	}
	var key any
	key, e = x509.ParsePKCS8PrivateKey(der)
	if e != nil {
		key, e = x509.ParseECPrivateKey(der)
	}
	if e != nil {
		return nil, fmt.Errorf("authorization key: %w", e)
	}
	priv, ok := key.(*ecdsa.PrivateKey)
	if !ok || priv.Curve != elliptic.P256() {
		return nil, errors.New("authorization key must be P-256")
	}
	if c.DBPath == "" {
		c.DBPath = "trader.db"
	}
	if e := prepareDatabase(c.DBPath); e != nil {
		return nil, fmt.Errorf("database security: %w", e)
	}
	db, e := sql.Open("sqlite", c.DBPath)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;
 CREATE TABLE IF NOT EXISTS users (user_id TEXT PRIMARY KEY, wallet_id TEXT NOT NULL, address TEXT NOT NULL, key_hash TEXT, key_prefix TEXT);
 CREATE UNIQUE INDEX IF NOT EXISTS user_key ON users(key_hash) WHERE key_hash IS NOT NULL;
 CREATE TABLE IF NOT EXISTS signals (user_id TEXT NOT NULL, signal_id TEXT NOT NULL, type TEXT NOT NULL, action TEXT NOT NULL, payload_hash TEXT NOT NULL, status TEXT NOT NULL, signature TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', request_id TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, PRIMARY KEY(user_id,signal_id));
 CREATE UNIQUE INDEX IF NOT EXISTS one_active_trade ON signals(user_id) WHERE status IN ('processing','submitting','unknown');
 UPDATE signals SET status='unknown',error='服务中断，结果需人工核查' WHERE status IN ('processing','submitting');`)
	if e != nil {
		db.Close()
		return nil, e
	}
	a := &App{cfg: c, db: db, publicKey: pub, privateKey: priv, client: &http.Client{Timeout: 25 * time.Second}, actions: map[string]Action{}}
	a.actions["jupiter.swap"] = &Swap{app: a}
	return a, nil
}
func (a *App) Close() error { return a.db.Close() }
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]string{"privyAppId": a.cfg.AppID, "signerId": a.cfg.SignerID, "policyId": a.cfg.PolicyID})
	})
	mux.HandleFunc("POST /api/wallet/bind", a.user(a.bind))
	mux.HandleFunc("GET /api/me", a.user(a.me))
	mux.HandleFunc("POST /api/keys", a.user(a.createKey))
	mux.HandleFunc("DELETE /api/keys", a.user(a.deleteKey))
	mux.HandleFunc("GET /api/signals", a.user(a.listSignals))
	mux.HandleFunc("POST /api/signals/{id}/resolve", a.user(a.resolveSignal))
	mux.HandleFunc("POST /api/signals", a.receive)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}
func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, code int, s string) { reply(w, code, map[string]string{"error": s}) }
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return e
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}
func (a *App) user(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		claims := &jwt.RegisteredClaims{}
		tok, e := jwt.ParseWithClaims(t, claims, func(t *jwt.Token) (any, error) {
			if t.Method != jwt.SigningMethodES256 {
				return nil, errors.New("invalid algorithm")
			}
			return a.publicKey, nil
		}, jwt.WithIssuer("privy.io"), jwt.WithAudience(a.cfg.AppID), jwt.WithExpirationRequired())
		if e != nil || !tok.Valid || claims.Subject == "" {
			fail(w, 401, "未登录或登录已过期")
			return
		}
		next(w, r, claims.Subject)
	}
}
func (a *App) bind(w http.ResponseWriter, r *http.Request, uid string) {
	var req struct {
		Address string `json:"address"`
	}
	if decode(w, r, &req) != nil || req.Address == "" {
		fail(w, 400, "钱包地址无效")
		return
	}
	u := "https://auth.privy.io/api/v1/users/" + url.PathEscape(uid)
	h, _ := http.NewRequestWithContext(r.Context(), "GET", u, nil)
	h.SetBasicAuth(a.cfg.AppID, a.cfg.AppSecret)
	h.Header.Set("privy-app-id", a.cfg.AppID)
	res, e := a.client.Do(h)
	if e != nil {
		fail(w, 502, "无法查询 Privy 钱包")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		fail(w, 502, "Privy 钱包查询失败")
		return
	}
	var data struct {
		Linked []struct {
			Type             string `json:"type"`
			Chain            string `json:"chain_type"`
			Address          string `json:"address"`
			ID               string `json:"id"`
			Delegated        bool   `json:"delegated"`
			WalletClientType string `json:"wallet_client_type"`
		} `json:"linked_accounts"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&data) != nil {
		fail(w, 502, "Privy 返回数据无效")
		return
	}
	var wallet Wallet
	for _, x := range data.Linked {
		if x.Type == "wallet" && x.Chain == "solana" && x.Address == req.Address && x.ID != "" && x.Delegated && x.WalletClientType == "privy" {
			wallet = Wallet{x.ID, x.Address}
			break
		}
	}
	if wallet.ID == "" {
		fail(w, 400, "未找到已授权的 Privy Solana 钱包，请先授权 signer")
		return
	}
	_, e = a.db.Exec(`INSERT INTO users(user_id,wallet_id,address) VALUES(?,?,?) ON CONFLICT(user_id) DO UPDATE SET key_hash=CASE WHEN users.wallet_id=excluded.wallet_id THEN users.key_hash ELSE NULL END,key_prefix=CASE WHEN users.wallet_id=excluded.wallet_id THEN users.key_prefix ELSE NULL END,wallet_id=excluded.wallet_id,address=excluded.address`, uid, wallet.ID, wallet.Address)
	if e != nil {
		fail(w, 500, "保存钱包失败")
		return
	}
	reply(w, 200, wallet)
}
func (a *App) me(w http.ResponseWriter, r *http.Request, uid string) {
	var wallet Wallet
	var prefix sql.NullString
	e := a.db.QueryRow(`SELECT wallet_id,address,key_prefix FROM users WHERE user_id=?`, uid).Scan(&wallet.ID, &wallet.Address, &prefix)
	if e == sql.ErrNoRows {
		reply(w, 200, map[string]any{"bound": false})
		return
	}
	if e != nil {
		fail(w, 500, "查询失败")
		return
	}
	reply(w, 200, map[string]any{"bound": true, "wallet": wallet, "key_prefix": prefix.String})
}
func (a *App) createKey(w http.ResponseWriter, r *http.Request, uid string) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		fail(w, 500, "生成密钥失败")
		return
	}
	key := "sk_live_" + base64.RawURLEncoding.EncodeToString(b)
	hash := sha256.Sum256([]byte(key))
	res, e := a.db.Exec(`UPDATE users SET key_hash=?,key_prefix=? WHERE user_id=?`, hex.EncodeToString(hash[:]), key[:16], uid)
	if e != nil {
		fail(w, 500, "保存密钥失败")
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fail(w, 400, "请先绑定钱包")
		return
	}
	reply(w, 201, map[string]string{"key": key})
}
func (a *App) deleteKey(w http.ResponseWriter, r *http.Request, uid string) {
	_, e := a.db.Exec(`UPDATE users SET key_hash=NULL,key_prefix=NULL WHERE user_id=?`, uid)
	if e != nil {
		fail(w, 500, "撤销失败")
		return
	}
	reply(w, 200, map[string]bool{"ok": true})
}
func (a *App) listSignals(w http.ResponseWriter, r *http.Request, uid string) {
	rows, e := a.db.Query(`SELECT signal_id,type,action,status,signature,error,request_id,created_at FROM signals WHERE user_id=? ORDER BY created_at DESC LIMIT 50`, uid)
	if e != nil {
		fail(w, 500, "查询失败")
		return
	}
	defer rows.Close()
	items := []Record{}
	for rows.Next() {
		var x Record
		if rows.Scan(&x.ID, &x.Type, &x.Action, &x.Status, &x.Signature, &x.Error, &x.RequestID, &x.CreatedAt) == nil {
			items = append(items, x)
		}
	}
	reply(w, 200, items)
}

// resolveSignal records an operator's reconciliation; it never asserts a chain outcome.
func (a *App) resolveSignal(w http.ResponseWriter, r *http.Request, uid string) {
	var v struct {
		Note string `json:"note"`
	}
	if decode(w, r, &v) != nil || len(strings.TrimSpace(v.Note)) < 10 || len(v.Note) > 500 {
		fail(w, 400, "请提供 10 至 500 字符的核查说明")
		return
	}
	res, err := a.db.Exec(`UPDATE signals SET status='reviewed',error=? WHERE user_id=? AND signal_id=? AND status='unknown'`, "人工核查: "+v.Note, uid, r.PathValue("id"))
	if err != nil {
		fail(w, 500, "保存核查结果失败")
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fail(w, 409, "信号不存在或无需核查")
		return
	}
	reply(w, 200, map[string]bool{"ok": true})
}

var signalID = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,128}$`)

func (a *App) receive(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !strings.HasPrefix(key, "sk_live_") {
		fail(w, 401, "API 密钥无效")
		return
	}
	h := sha256.Sum256([]byte(key))
	keyHash := hex.EncodeToString(h[:])
	// Reject invalid credentials before reading their bodies. This is only a
	// preliminary check: acceptance below rechecks the key inside a transaction.
	var exists int
	if e := a.db.QueryRowContext(r.Context(), `SELECT 1 FROM users WHERE key_hash=?`, keyHash).Scan(&exists); e == sql.ErrNoRows {
		fail(w, 401, "API 密钥无效")
		return
	} else if e != nil {
		fail(w, 500, "无法验证 API 密钥")
		return
	}
	var s Signal
	if decode(w, r, &s) != nil || !signalID.MatchString(s.ID) {
		fail(w, 400, "信号格式或 id 无效")
		return
	}
	action, ok := a.actions[s.Action]
	if !ok || s.Type != "trade" {
		fail(w, 400, "不支持的信号或动作")
		return
	}
	if e := action.Validate(s.Params); e != nil {
		fail(w, 400, e.Error())
		return
	}
	canonical, e := jsoncanonicalizer.Transform(s.Params)
	if e != nil {
		fail(w, 400, "参数无效")
		return
	}
	payload, _ := json.Marshal([]string{s.Type, s.Action, string(canonical)})
	sum := sha256.Sum256(payload)
	finger := hex.EncodeToString(sum[:])
	now := time.Now().UTC().Format(time.RFC3339Nano)
	// The key lookup and insertion must be ordered atomically with key rotation,
	// revocation, and wallet rebinding. Accepted signals may complete afterwards.
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		fail(w, 500, "无法受理信号")
		return
	}
	defer tx.Rollback()
	var uid string
	var wallet Wallet
	e = tx.QueryRowContext(r.Context(), `SELECT user_id,wallet_id,address FROM users WHERE key_hash=?`, keyHash).Scan(&uid, &wallet.ID, &wallet.Address)
	if e == sql.ErrNoRows {
		fail(w, 401, "API 密钥无效")
		return
	}
	if e != nil {
		fail(w, 500, "无法验证 API 密钥")
		return
	}
	_, e = tx.ExecContext(r.Context(), `INSERT INTO signals(user_id,signal_id,type,action,payload_hash,status,created_at) VALUES(?,?,?,?,?,'processing',?)`, uid, s.ID, s.Type, s.Action, finger, now)
	if e != nil {
		var existing, st, sig, msg, requestID, created string
		er := tx.QueryRowContext(r.Context(), `SELECT payload_hash,status,signature,error,request_id,created_at FROM signals WHERE user_id=? AND signal_id=?`, uid, s.ID).Scan(&existing, &st, &sig, &msg, &requestID, &created)
		if er == nil {
			if existing != finger {
				fail(w, 409, "信号 ID 已用于不同内容")
				return
			}
			reply(w, 200, Record{s.ID, s.Type, s.Action, st, sig, msg, requestID, created})
			return
		}
		fail(w, 409, "已有交易处理中或待核查，请勿重复下单")
		return
	}
	if e = tx.Commit(); e != nil {
		fail(w, 500, "无法保存信号")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	var requestID string
	mark := func(id string) error {
		requestID = id
		_, e := a.db.Exec(`UPDATE signals SET status='submitting',request_id=? WHERE user_id=? AND signal_id=?`, id, uid, s.ID)
		return e
	}
	sig, uncertain, err := action.Execute(ctx, wallet, s.Params, mark)
	status := "succeeded"
	msg := ""
	if err != nil {
		status = "failed"
		msg = err.Error()
		if uncertain {
			status = "unknown"
		}
	}
	if _, e = a.db.Exec(`UPDATE signals SET status=?,signature=?,error=? WHERE user_id=? AND signal_id=?`, status, sig, msg, uid, s.ID); e != nil {
		log.Printf("persist signal outcome: %v", e)
		fail(w, 500, "交易结果保存失败，请人工核查")
		return
	}
	reply(w, 200, Record{s.ID, s.Type, s.Action, status, sig, msg, requestID, now})
}
func Env(k string) string { return strings.TrimSpace(os.Getenv(k)) }
