# VitaCore MCP 的 OAuth 2.1 接入

仅作用于无状态 `/mcp`。一个实例对应一个所有者、一个租户和一个 HTTPS 来源。默认关闭。原有服务端密钥、stdio、legacy 保持原来的认证方式。OAuth 不授予后台或内部接口权限。

## 部署

1. 在 PostgreSQL 18 实例上运行 `make migrate`（至 0019），为网关和本地 CLI 配置相同的租户、数据库和 `PAVO_OAUTH_ISSUER=https://vita.example.org`。来源只含协议、主机及可选端口。配置不同的强随机 `PAVO_MEMORY_API_KEY` 和 `PAVO_ADMIN_API_KEY`。仅在本机启动网关。
2. 如已知应用官方回调，用 `PAVO_OAUTH_REDIRECT_URIS` 配置逗号分隔的完整 HTTPS 回调清单。留空允许客户端自助登记 HTTPS 回调，每次授权仍需核对完整地址。任何人都能注册，注册身份未经认证。不要仅凭应用名批准。改变清单前请撤销不再信任的已授权客户端。
3. 反代示例见 [Nginx 配置](../deploy/oauth-relay.nginx.example)。将 DEVICE_KEY 替换为设备独有的随机 base64url 密钥，AGENT_KEY 替换为服务端记忆密钥，按实际网络修改监听地址。渲染文件仅允许所有者读取，禁止提交。仅用 OAuth 时删除设备密钥匹配块。公网强制 HTTPS，源站保持私有，不记录请求头、表单、查询串，不缓存授权页或令牌响应。不要在这些路径前再加会跳转到网页登录的网关。
4. 同时启用[密匣](VAULT.md)时使用密匣文档的路径清单。仅启用 MCP 与 OAuth 时使用以下正则。反代仍需独立限制路径，不能把整个网关对外发布。

```text
^/(mcp|[.]well-known/oauth-(authorization-server|protected-resource(/mcp)?)|oauth/(register|authorize|token|revoke))$
```

5. 重启网关。检查无凭据 POST /mcp 返回 401 和 WWW-Authenticate，发现地址返回 200，公网 /admin/ 和 /internal/ 不可达。

Codex 桌面另有可选的[设备密钥远程采集](REMOTE_CAPTURE.md)。网页和移动端可直接使用[模型主动写入](MCP_AGENT.md#网页和移动端没有采集器时)，无需配置设备密钥。

## 设置固定账号

在服务器本机管理台打开「假面 → OAuth 登录」，使用现有管理员凭据设置一个独立的账号和 15–128 个字符的密码。没有默认密码。管理接口 `/admin/api/oauth-owner` 要求回环来源及管理员密钥。GET 仅读取账号名和签发来源，PUT 接受 username、password，DELETE 关闭密码登录。重设和关闭密码不撤销已发出的令牌，可另用下方撤销命令处理。

每个租户和签发来源共用一个所有者账号，PG 仅保存随机盐及 Argon2id 密码摘要。密码校验限制频率与并发。Android、Windows、macOS 等平台只需客户端能打开浏览器完成 OAuth 授权码与 PKCE 流程。密码仅提交给自己的 VitaCore 授权页，不能作为客户端密钥或直接向令牌接口换取令牌。

## 用 Gemini 或其他客户端连接

在 Gemini 网页端 Connected Apps 中添加自定义应用，输入 `https://vita.example.org/mcp`。支持动态注册的客户端无须填写 Mac 密钥。Google 会自行决定账号和地区可用性，参见 [Gemini 自定义应用说明](https://support.google.com/gemini/answer/17209137) 和 [OAuth 接入说明](https://developers.google.com/connected-apps/mcp/oauth)。

看到 VitaCore 同意页后，检查浏览器地址为你自己的 HTTPS 来源，回调地址和应用提供方公布的地址完全一致。确认应用可接收个人数据并操作记忆后，输入 VitaCore 账号密码并确认。未设置密码或需要备用登录时，可在服务器项目目录用本人终端运行以下命令获取验证码。

```sh
bin/pavo oauth pin
```

将输出仅粘贴到 VitaCore 同意页。验证码十分钟有效，仅能用一次。不要发给客户端、聊天机器人或其他人。未主动发起或无法核实回调时点拒绝。授权后可让应用调用 bootstrap_session 验证。客户端是否自动加载人格、自动采集对话取决于客户端实现。

```sh
bin/pavo oauth list
bin/pavo oauth revoke CLIENT_ID
```

list 列出有未过期授权码或授权的客户端。revoke 删除该客户端及其所有授权，无须重启，不影响其他客户端。请限制主机和数据库访问权，能使用该 CLI 的人具备发放验证码的能力。

## Gemini 保持连接

根据 [Google Connected Apps 的持久连接要求](https://developers.google.com/connected-apps/mcp/oauth)，使用密钥认证并实际授权到 Google 自定义 MCP 回调的客户端在刷新时会收到原刷新令牌。新旧访问令牌在各自的 2 小时有效期内可并行使用，撤销授权会同时使它们失效。公开客户端仍执行单次刷新令牌轮换。

新授权在同意页默认勾选「保持连接」，每次成功刷新后有效期延长至 90 天。即使没有主动聊天，平台后台刷新也可让连接持续有效。取消勾选后本次授权固定 90 天。升级不会改写已有连接的到期日，已有的滚动授权在下次成功刷新时按新期限续期。若 Google 仅保存了升级前已轮换失效的旧令牌，需要重新连接一次。通过 `pavo oauth list` 查看有效期，使用 `pavo oauth revoke CLIENT_ID` 停止续期。

网关日志中的 `oauth refreshed` 仅标记是否固定刷新令牌和是否滚动续期，`oauth refresh rejected` 标记旧令牌重放是否导致撤销。不记录令牌或验证码。

## 浏览器提交后返回 invalid_request

重新从客户端发起连接，避免使用浏览器缓存的旧授权页。同意页 GET 应返回 `Referrer-Policy: strict-origin`，反代应保留浏览器的 Origin 和 Cookie。覆盖为 `no-referrer` 会让浏览器原生表单提交携带 `Origin: null`，在验证码校验前被拒绝。不要放宽来源检查或在代理中伪造 Origin。测试时用浏览器提交无效测试值，预期显示验证码错误。

## API 与授权边界

| 路径 | 行为 |
|---|---|
| GET /.well-known/oauth-protected-resource 或同路径追加 /mcp | MCP 资源及授权服务器发现 |
| GET /.well-known/oauth-authorization-server | 授权端点、认证方式、S256、授权类型 |
| POST /oauth/register | JSON 动态注册，redirect_uris 必填，最多 8 个 HTTPS 回调。支持 none、client_secret_basic（默认）、client_secret_post。机密客户端的密钥仅返回一次 |
| GET、POST /oauth/authorize | 仅授权码模式，S256 强制，精确匹配 redirect_uri。同意页需要安全 Cookie 和同源表单提交。授权码 90 秒有效 |
| POST /oauth/token | 表单提交 authorization_code 和 code_verifier，或 refresh_token。访问令牌 2 小时，默认授权 90 天，可选择滚动续期 |
| POST /oauth/revoke | 以注册时的认证方式提交 token，撤销对应的一组令牌 |
| POST /mcp | Authorization Bearer，固定 mcp 范围，Agent 权限，沿用现有情境和隐私隔离 |

唯一资源为签发来源加 /mcp。客户端应在授权和换令牌时提供 resource，缺省绑定到本实例的唯一资源；不接受其他目标。令牌仅存摘要。普通客户端每次刷新立即替换访问和刷新令牌，重复提交旧刷新令牌会撤销该组授权，客户端应串行刷新。无活跃授权且注册超过七天的客户端可能在后续注册时清理。动态注册有限流。

该实现不提供隐式流、密码流、OIDC 身份断言或任意权限范围。设计参考 [MCP 授权规范](https://modelcontextprotocol.io/specification/latest/basic/authorization)。

## 验证与停用

```sh
PAVO_CONFIG="$PWD/.env" PAVO_TEST_OAUTH_PG=1 go test -race ./internal/oauth ./internal/mcp
```

PG 测试需有创建 schema 权限，使用随机 schema 验证迁移和回滚。停用时先撤销授权，恢复仅 /mcp 的隧道和原有设备认证，再清空签发来源并重启。仅关闭功能不会删除未过期授权。
