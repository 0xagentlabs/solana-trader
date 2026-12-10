package main

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/joho/godotenv"
	"golang.org/x/term"
)

type setupField struct {
	key, help string
	secret    bool
}

var requiredSetupFields = []setupField{
	{"PRIVY_APP_ID", "Privy Dashboard 应用的 App ID", false},
	{"PRIVY_APP_SECRET", "Privy Dashboard 应用的 App Secret", true},
	{"PRIVY_VERIFICATION_KEY", "Privy 应用的 Verification Key（PEM；可粘贴多行）", false},
	{"PRIVY_AUTHORIZATION_KEY", "Authorization key 私钥（wallet-auth: 格式，或使用字面 \\n 的单行 PEM）", true},
	{"PRIVY_SIGNER_ID", "Authorization keys 中的 Key quorum ID", false},
	{"PRIVY_POLICY_ID", "Privy Policies 中的 Policy ID", false},
	{"MAX_INPUT_AMOUNT", "单笔输入上限（代币最小单位，非美元）", false},
}

func setupIfNeeded(in *os.File, out io.Writer) error {
	var missing []setupField
	for _, field := range requiredSetupFields {
		if strings.TrimSpace(os.Getenv(field.key)) == "" {
			missing = append(missing, field)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if !term.IsTerminal(int(in.Fd())) {
		keys := make([]string, 0, len(missing))
		for _, field := range missing {
			keys = append(keys, field.key)
		}
		return fmt.Errorf("缺少必需配置：%s；请在交互终端运行，或通过环境变量/.env 配置", strings.Join(keys, ", "))
	}
	fmt.Fprintln(out, "检测到缺少配置，进入交互式设置。获取方法见 README.md。按 Ctrl+C 取消。")
	values := make(map[string]string)
	for _, field := range missing {
		for {
			fmt.Fprintf(out, "\n%s — %s\n> ", field.key, field.help)
			var value string
			var err error
			if field.secret {
				var b []byte
				b, err = term.ReadPassword(int(in.Fd()))
				fmt.Fprintln(out)
				value = string(b)
			} else {
				value, err = readTerminalLine(in)
				if err == nil && field.key == "PRIVY_VERIFICATION_KEY" && strings.TrimSpace(value) == "-----BEGIN PUBLIC KEY-----" {
					for !strings.Contains(value, "-----END PUBLIC KEY-----") {
						var line string
						line, err = readTerminalLine(in)
						if err != nil {
							break
						}
						value += "\n" + line
					}
				}
			}
			if err != nil {
				return fmt.Errorf("读取 %s: %w", field.key, err)
			}
			value = strings.TrimSpace(value)
			if err := validateSetupValue(field.key, value); err != nil {
				fmt.Fprintf(out, "输入无效：%v，请重新输入。\n", err)
				continue
			}
			values[field.key] = value
			break
		}
	}
	if err := saveSetupValues(".env", values); err != nil {
		return fmt.Errorf("保存配置: %w", err)
	}
	for key, value := range values {
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	fmt.Fprintln(out, "配置已保存至当前目录的 .env（权限 0600）。")
	return nil
}

// Read one byte at a time so a buffered reader cannot consume input intended for ReadPassword.
func readTerminalLine(r io.Reader) (string, error) {
	var b strings.Builder
	buf := make([]byte, 1)
	for b.Len() < 65536 {
		n, err := r.Read(buf)
		if n > 0 {
			if buf[0] == '\n' {
				return strings.TrimSuffix(b.String(), "\r"), nil
			}
			b.WriteByte(buf[0])
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("输入过长")
}

func validateSetupValue(key, value string) error {
	if value == "" {
		return errors.New("此项不能为空")
	}
	switch key {
	case "MAX_INPUT_AMOUNT":
		n, ok := new(big.Int).SetString(value, 10)
		if !ok || n.Sign() <= 0 {
			return errors.New("请输入大于零的整数")
		}
	case "PRIVY_VERIFICATION_KEY":
		pub, err := jwt.ParseECPublicKeyFromPEM([]byte(strings.ReplaceAll(value, `\n`, "\n")))
		if err != nil || pub.Curve != elliptic.P256() {
			return errors.New("请输入 P-256 PEM 公钥")
		}
	case "PRIVY_AUTHORIZATION_KEY":
		raw := strings.ReplaceAll(strings.TrimPrefix(value, "wallet-auth:"), `\n`, "\n")
		var der []byte
		if block, _ := pem.Decode([]byte(raw)); block != nil {
			der = block.Bytes
		} else {
			var err error
			der, err = base64.StdEncoding.DecodeString(raw)
			if err != nil {
				return errors.New("请输入有效的授权私钥")
			}
		}
		parsed, err := x509.ParsePKCS8PrivateKey(der)
		if err != nil {
			parsed, err = x509.ParseECPrivateKey(der)
		}
		priv, ok := parsed.(*ecdsa.PrivateKey)
		if err != nil || !ok || priv.Curve != elliptic.P256() {
			return errors.New("请输入 P-256 授权私钥")
		}
	}
	return nil
}

func saveSetupValues(path string, values map[string]string) error {
	var contents []byte
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return errors.New(".env 必须是普通文件，不能是符号链接")
		}
		contents, err = os.ReadFile(path)
		if err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	// Encode and round-trip check each value, including literal backslashes and dollar signs.
	var lines strings.Builder
	encodedValues := make(map[string]string, len(values))
	for key, value := range values {
		if strings.ContainsAny(value, "'\r\n") {
			value = strings.ReplaceAll(value, "\r\n", "\n")
			if strings.ContainsAny(value, "'\r") {
				return fmt.Errorf("%s 包含不支持的字符", key)
			}
			value = strings.ReplaceAll(value, "\n", `\n`)
		}
		encodedValues[key] = value
		fmt.Fprintf(&lines, "%s='%s'\n", key, value)
	}
	if len(contents) > 0 && contents[len(contents)-1] != '\n' {
		contents = append(contents, '\n')
	}
	contents = append(contents, []byte("\n# 交互式配置（后面的值覆盖前面的同名配置）\n"+lines.String())...)
	parsed, err := godotenv.Parse(bufio.NewReader(strings.NewReader(string(contents))))
	if err != nil {
		return errors.New("生成的 .env 格式无效")
	}
	for key, value := range encodedValues {
		if parsed[key] != value {
			return fmt.Errorf("%s 无法安全保存为 dotenv 格式", key)
		}
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".env-setup-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(contents)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}
