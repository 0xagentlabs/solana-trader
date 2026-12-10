package app

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"

	"github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
)

type Swap struct{ app *App }
type swapParams struct {
	InputMint   string `json:"input_mint"`
	OutputMint  string `json:"output_mint"`
	Amount      string `json:"amount"`
	SlippageBps int    `json:"slippage_bps"`
}

var mintPattern = regexp.MustCompile(`^[1-9A-HJ-NP-Za-km-z]{32,44}$`)

func (s *Swap) parse(raw json.RawMessage) (swapParams, error) {
	var p swapParams
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e := d.Decode(&p); e != nil {
		return p, errors.New("swap 参数无效")
	}
	if !mintPattern.MatchString(p.InputMint) || !mintPattern.MatchString(p.OutputMint) || p.InputMint == p.OutputMint {
		return p, errors.New("代币 mint 地址无效")
	}
	amount, ok := new(big.Int).SetString(p.Amount, 10)
	if !ok || amount.Sign() <= 0 || len(p.Amount) > 20 {
		return p, errors.New("amount 必须是正整数最小单位")
	}
	max, ok := new(big.Int).SetString(s.app.cfg.MaxAmount, 10)
	if !ok || max.Sign() <= 0 || amount.Cmp(max) > 0 {
		return p, errors.New("amount 超出服务端限额")
	}
	if p.SlippageBps < 1 || p.SlippageBps > 500 {
		return p, errors.New("slippage_bps 必须在 1 到 500 之间")
	}
	return p, nil
}
func (s *Swap) Validate(raw json.RawMessage) error { _, e := s.parse(raw); return e }
func (s *Swap) Execute(ctx context.Context, wallet Wallet, raw json.RawMessage, mark func(string) error) (string, bool, error) {
	p, e := s.parse(raw)
	if e != nil {
		return "", false, e
	}
	q := url.Values{"inputMint": {p.InputMint}, "outputMint": {p.OutputMint}, "amount": {p.Amount}, "taker": {wallet.Address}, "slippageBps": {strconv.Itoa(p.SlippageBps)}}
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.jup.ag/swap/v2/order?"+q.Encode(), nil)
	if s.app.cfg.JupiterKey != "" {
		req.Header.Set("x-api-key", s.app.cfg.JupiterKey)
	}
	res, e := s.app.client.Do(req)
	if e != nil {
		return "", false, errors.New("Jupiter 报价请求失败")
	}
	var order struct {
		Transaction string `json:"transaction"`
		RequestID   string `json:"requestId"`
		Error       string `json:"errorMessage"`
	}
	e = json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&order)
	res.Body.Close()
	if e != nil || res.StatusCode != 200 || order.Transaction == "" || order.RequestID == "" {
		return "", false, errors.New("Jupiter 未返回可执行订单")
	}
	signed, e := s.app.sign(ctx, wallet.ID, order.Transaction)
	if e != nil {
		return "", false, e
	}
	body, _ := json.Marshal(map[string]string{"signedTransaction": signed, "requestId": order.RequestID})
	req, _ = http.NewRequestWithContext(ctx, "POST", "https://api.jup.ag/swap/v2/execute", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if s.app.cfg.JupiterKey != "" {
		req.Header.Set("x-api-key", s.app.cfg.JupiterKey)
	}
	if e = mark(order.RequestID); e != nil {
		return "", false, errors.New("无法记录提交状态")
	}
	res, e = s.app.client.Do(req)
	if e != nil {
		return "", true, errors.New("提交结果未知，请核查后再操作")
	}
	defer res.Body.Close()
	var result struct {
		Status    string `json:"status"`
		Signature string `json:"signature"`
	}
	e = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result)
	if e != nil || res.StatusCode != 200 || result.Status != "Success" || result.Signature == "" {
		return result.Signature, true, errors.New("Jupiter 执行结果未确认，请核查交易")
	}
	return result.Signature, false, nil
}
func (a *App) sign(ctx context.Context, id, tx string) (string, error) {
	u := "https://api.privy.io/v1/wallets/" + url.PathEscape(id) + "/rpc"
	body := map[string]any{"method": "signTransaction", "params": map[string]string{"transaction": tx, "encoding": "base64"}}
	payload := map[string]any{"version": 1, "method": "POST", "url": u, "body": body, "headers": map[string]string{"privy-app-id": a.cfg.AppID}}
	raw, _ := json.Marshal(payload)
	canonical, e := jsoncanonicalizer.Transform(raw)
	if e != nil {
		return "", errors.New("生成签名请求失败")
	}
	hash := sha256.Sum256(canonical)
	sig, e := ecdsa.SignASN1(rand.Reader, a.privateKey, hash[:])
	if e != nil {
		return "", errors.New("签署授权请求失败")
	}
	encoded, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(encoded))
	req.SetBasicAuth(a.cfg.AppID, a.cfg.AppSecret)
	req.Header.Set("privy-app-id", a.cfg.AppID)
	req.Header.Set("privy-authorization-signature", base64.StdEncoding.EncodeToString(sig))
	req.Header.Set("Content-Type", "application/json")
	res, e := a.client.Do(req)
	if e != nil {
		return "", errors.New("Privy 签名请求失败")
	}
	defer res.Body.Close()
	var response struct {
		Data struct {
			Signed string `json:"signed_transaction"`
		} `json:"data"`
	}
	e = json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&response)
	if e != nil || res.StatusCode != 200 || response.Data.Signed == "" {
		return "", fmt.Errorf("Privy 拒绝签名或授权不匹配 (HTTP %d)", res.StatusCode)
	}
	return response.Data.Signed, nil
}
