# Signal Desk

Privy 用户嵌入式 Solana 钱包 + Jupiter Swap V2 的交易信号原型。Web 登录创建钱包，用户明确授权服务端 signer 和 Privy policy，生成专属 API 密钥；外部策略通过 HTTP 信号触发 Swap。后端 Go，前端 Vite + React，SQLite 持久化。

**这是主网交易原型，不是已经过实盘验证或生产审计的系统。** 当前使用 Jupiter 主网 API，信号可以真实花费钱包资产和手续费。先用小额钱包和严格策略验证。

## 配置来源

1. 登录 [Privy Dashboard](https://dashboard.privy.io)，创建应用，配置登录方式、允许的域名和 Solana embedded wallet。
2. 在 **Configuration → App settings → Basics** 获取 `PRIVY_APP_ID`。同页 **API keys → New secret** 创建 `PRIVY_APP_SECRET`；本项目需要调用钱包签名接口，应选择 **Full access**。生成后安全保存，丢失需重新生成。参见 [App secrets 文档](https://docs.privy.io/basics/get-started/dashboard/app-secrets)。
3. 在应用设置中找到 **Verification key**，复制用于验证用户 access token 的 PEM 公钥，填写 `PRIVY_VERIFICATION_KEY`。轮换验证公钥后也要更新这里；它不同于 authorization key。
4. 在 **Wallet infrastructure → Authorization keys → Create new key** 创建 signer。创建窗口显示的 **Key quorum ID** 填入 `PRIVY_SIGNER_ID`；对应的 P-256 私钥填入 `PRIVY_AUTHORIZATION_KEY`。安全保存私钥，Privy 无法恢复。参见 [配置 signers](https://docs.privy.io/wallets/using-wallets/signers/configure-signers)。
5. 在 **Wallet infrastructure → Policies** 创建 Solana policy，将 Policy ID 填入 `PRIVY_POLICY_ID`。确认策略适用于该 signer，并测试其对 Solana `signTransaction` 与所选 Jupiter 路由的实际约束。填写 ID 不代表策略足够严格，避免允许任意签名。参见 [Privy policies](https://docs.privy.io/controls/policies/overview)、[添加 signer](https://docs.privy.io/wallets/using-wallets/signers/add-signers)。
6. `MAX_INPUT_AMOUNT` 是每笔输入代币的**最小单位**正整数，不区分 mint。例如 `10000000` 是 0.01 SOL，对 6 位小数代币则是 10 个代币；它不是 USD 限额，也不是日累计限额。请按交易场景设置，并另设 Privy policy 和外部风险控制。
7. 可选：在 [Jupiter Developer Portal](https://developers.jup.ag/portal) 获取 `JUPITER_API_KEY` 并写入 `.env`；可获得更高请求限额。[Swap V2](https://developers.jup.ag/docs/swap/order-and-execute) 的 `/order`、`/execute` 默认访问主网。

启动程序时，如必填项缺失且输入来自交互终端，将提示填写缺失项，已有值不会被询问。App Secret 和 authorization key 输入时不回显；Verification key 可粘贴多行 PEM，authorization key 使用 Privy 的 `wallet-auth:` 格式，或将 PEM 换行写成字面 `\n` 后以单行输入。所有必填项输入完成后，程序将值写入当前目录的 `.env`，权限设为 `0600`，然后继续启动；中途取消不会保存本次输入。验证仅检查格式，不能证明密钥与应用、signer 或 policy 匹配。可选的 Jupiter API key 需手动填写。

也可手动复制 `.env.example` 为 `.env` 并编辑，或使用环境变量。手动填写多行 PEM 时，用字面 `\n` 表示换行，并用单引号包住整个值。不要把 App Secret、authorization 私钥、`.env` 或数据库提交到版本库；用户钱包私钥不进入本服务。

## 启动

一键安装最新 GitHub Release（Linux/macOS，amd64/arm64；需要 `curl`、`tar` 和 `sha256sum` 或 `shasum`）：

```sh
curl -fsSL https://raw.githubusercontent.com/0xagentlabs/solana-trader/main/install.sh | sh
# 启动后按提示填写缺失的必填配置：
~/.local/bin/signal-desk
```

安装脚本校验 Release 的 SHA-256，将程序安装到 `~/.local/bin`，并在当前目录没有 `.env` 时以 `0600` 权限创建配置文件；已有配置不会被覆盖。可设置 `INSTALL_DIR` 更改程序安装目录，或下载脚本后使用 `VERSION=v1.2.3 sh install.sh` 安装指定版本。如果该目录已加入 `PATH`，也可以直接运行 `signal-desk`。安装不会启动服务。

从本地源码安装当前 checkout（需要下方列出的构建工具）：

```sh
INSTALL_FROM_SOURCE=1 ./install.sh
```

源码构建需要 Go 1.24+、Node.js 22+、npm 和 make。

```sh
# 启动后按提示填写缺失的必填配置。
make run
```

打开 `http://127.0.0.1:8080`。二进制和 `go run ./cmd/server` 启动时自动读取**当前工作目录**的 `.env`；从其他目录启动时，需要切换到配置所在目录。已有进程环境变量优先；`.env` 不存在或必填项缺失时，在交互终端启动配置向导，非交互环境列出缺失项并退出。`.env` 格式错误或读取失败时停止启动。`.env` 使用 dotenv 格式，不执行 shell 命令；`--version` 不加载配置。`make run` 构建并运行自带前端的二进制，也可以通过环境变量提供配置，运行 `make build` 生成 `bin/signal-desk`。前端开发时运行 `cd web && npm run dev`，Vite 将 `/api` 代理到 `127.0.0.1:8080`；后端需同时运行。源码开发使用 `go run ./cmd/server` 时，从 `web/dist` 加载页面；设置 `WEB_DIR` 可显式指定静态文件目录并覆盖内嵌页面。

## 构建与发布

`make help` 列出命令；`make test` 运行 Go 竞态检测，`make vet` 执行静态检查，`make release` 生成 Linux 和 macOS 的 amd64、arm64 压缩包以及 `dist/SHA256SUMS`。每个压缩包包含独立的服务端二进制、README 和配置模板，无须额外部署前端。当前数据库权限检查基于 POSIX 文件权限，因此尚未提供 Windows 版本。

在 GitHub 推送 `vMAJOR.MINOR.PATCH` 格式的标签后，`.github/workflows/ci.yml` 会先执行测试和构建，通过后交叉编译四个平台并创建 GitHub Release。需要仓库允许 Actions 写入内容；这是发布流程，不会因为普通分支推送而创建 Release。将项目推送到 GitHub 仓库后即可使用该流程。

```sh
# 本地构建并指定版本检查使用的 GitHub 仓库
make build VERSION=v1.2.3 REPO=owner/repository
./bin/signal-desk --version

# 在项目连接 GitHub 后，通过标签发布
git tag v1.2.3
git push origin v1.2.3
```

正式版本启动后会在后台访问对应 GitHub 仓库的最新公开 Release，比较版本并在日志中提示；检查最多等待 3 秒，不影响服务启动，也不会下载或替换文件。公开仓库无需凭据；私有仓库可以设置 `UPDATE_GITHUB_TOKEN`，使用仅具有该仓库 contents 读取权限的 GitHub fine-grained token。token 仅用于向 GitHub API 授权请求，并存放在受限的环境变量或密钥管理器中。版本比较使用语义化版本，GitHub 的 latest 接口通常不返回预发布版本。开发版或未指定仓库时跳过检查；本地构建可在运行时通过 `UPDATE_REPOSITORY=owner/repository` 指定仓库，或设置 `CHECK_FOR_UPDATES=false` 关闭检查。私有仓库未配置 token、访问被拒绝、限流或网络不可用时会记录检查失败，服务继续运行。

登录后，等待 Privy 自动创建 Solana 钱包，点击“授权并绑定钱包”，完成 Privy 授权提示，再生成 API 密钥。密钥只显示一次；轮换和撤销会阻止旧密钥的信号被继续受理。**已经受理的信号仍可能签名或落地**，并且撤销密钥不会撤销 Privy signer。如需撤销 signer，请通过 Privy 的钱包/控制台流程操作。钱包必须有足够的输入代币和交易费用。

新建的 `.env` 只允许文件所有者读取和修改。已有 `.env` 请在使用前确认所有权并执行 `chmod 600 .env`，避免通过备份、日志或版本控制泄露；如果凭据曾被非授权用户读取，应轮换 Privy App Secret 和 authorization key 并检查 signer 授权。更推荐从受限的密钥管理器注入环境变量。

数据库必须是普通本地文件，不能使用 SQLite URI 或内存数据库。数据库所在目录不能被组用户或其他用户写入；数据库及现有的 `-wal`、`-shm`、`-journal` 文件必须是 `0600` 的普通文件。服务会以 `0600` 创建新数据库，并拒绝权限不安全的现有文件。升级已有部署时，请先停止服务、备份数据，确认文件所有权后将数据库及存在的附属文件改为 `0600`；备份文件也需同样保护。

## 信号 API

```sh
curl -X POST http://127.0.0.1:8080/api/signals \
  -H 'Authorization: Bearer sk_live_REPLACE_ME' \
  -H 'Content-Type: application/json' \
  -d '{
    "id":"my-strategy-2026-001",
    "type":"trade",
    "action":"jupiter.swap",
    "params":{
      "input_mint":"So11111111111111111111111111111111111111112",
      "output_mint":"EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v",
      "amount":"10000000",
      "slippage_bps":50
    }
  }'
```

- `id` 由调用方生成，在该用户范围内唯一，限 1–128 个英文字母、数字、`.`、`_`、`:`、`-`。同一 ID 和相同内容返回已有状态；内容不同返回 409。业务重试必须重用原 ID。参数 JSON 的键顺序不影响去重。
- `type` 当前为 `trade`，`action` 为 `jupiter.swap`；`amount` 是十进制整数**字符串**，`slippage_bps` 为 1–500。接口按 ExactIn 交易，Jupiter 手续费、优先费和路由结果以实际订单为准。
- 正常受理的 HTTP 200 包含 `status`：`processing`、`submitting`、`succeeded`、`failed`、`unknown` 或 `reviewed`。`succeeded` 表示 Jupiter Execute 返回 Success 和签名；`failed` 是提交之前失败；`unknown` 表示提交后结果无法确认。结果可能包含 `signature` 和 Jupiter `request_id`。接口本次同步等待结果，网络断开后服务端仍会执行；再次查询应使用同一 ID。
- 用户同时只允许一笔 `processing` / `submitting` / `unknown` 信号，防止并发及结果不明时重复交易。服务进程重启时未完成记录变为 `unknown`。在确认链上结果且交易已无法继续落地后，登录控制台记录人工核查，或使用 Privy access token 调用 `POST /api/signals/{id}/resolve`，JSON 为 `{"note":"至少十个字符的核查说明"}`。这只记录人工核查、解除阻塞，不证明交易成功或失败。不要仅凭超时或缺少签名就认定未成交。可根据交易记录中的 Jupiter request ID、Solana 链上记录和 Jupiter 支持信息核查。
- Web 接口使用 Privy access token；信号入口使用单独 API 密钥。数据库保存 SHA-256 哈希而非明文 API 密钥。前端的“最近交易”展示最近 50 条。

## 扩展

在 `internal/app` 中实现 `Action` 的 `Validate` / `Execute`，在 `New` 的 `actions` 注册。`mark(requestID)` 必须在任何可能广播交易的网络请求之前持久化提交状态；广播结果不确定时返回 `uncertain=true`。扩展信号类型时，同时修改 `receive` 的类型校验并定义版本化的参数约定。当前接口只提供交易动作，不接受用户直接提供任意交易或原始签名请求。

## 已知限制和上线前工作

- 当前 SQLite 只支持**单实例运行**；不要同时启动多个服务连接同一个数据库。无后台队列、自动对账、交易状态回查或多节点协调；中断时可能需要人工处理。
- 不具备针对每个 mint 的白名单、单笔 USD/日累计限额、价格偏离与流动性检查、精确余额检查或独立审批。全局最小单位限额不能替代这些控制。Pri​​vy policy 的可表达性和 Jupiter 路由变动需单独验证。
- API key 当前是高权限 bearer 密钥，没有独立权限范围、到期时间、IP 白名单或服务端限流。生产环境需要 HTTPS、网关限流、密钥轮换与审计、可靠密钥管理、数据库备份，以及安全审计。禁止把后端密钥暴露给浏览器或客户端代码。
- 当前未提供真正的链上集成验证、自动测试网部署、自动追踪落地或可观测性告警。Jupiter 的网络失败、策略拒绝和交易超时应在使用真实小额资金前进行端到端验证。

## 验证

```sh
go test ./...
cd web && npm run build
```

测试覆盖信号去重、未确认状态阻塞与人工核查、参数限制、Privy 请求签名，以及模拟的 Jupiter → Privy → Jupiter 交易流程。模拟测试不证明真实 Privy policy 或主网交易成功。
