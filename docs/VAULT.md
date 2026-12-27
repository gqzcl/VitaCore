# 密匣 v1

## 第一次使用

1. 在已启用 [Access 管理登录](INTEGRATION_PITFALLS.md#独立管理域名与-cloudflare-access) 的设备上，通过 GitHub 验证后点「08 密匣」，即可直接创建，无需输入管理员密钥。也可在运行 VitaCore 的主机用浏览器打开 [本机密匣](http://127.0.0.1:8080/vault/)，也可以从管理台顶栏进入「08 密匣」。回环地址需要本机管理员凭据。页面优先使用同源管理台已保存的凭据，缺少时允许手动输入。
2. 选一个独立的长主密码，至少 15 个字符。不要复用 OAuth 登录密码。单独保存仅显示一次的恢复码，下载加密备份，二者分开放置。初始化后重新解锁。
3. 在自己的其他设备打开部署域名下的 `/vault/`，核对 HTTPS 域名后输入主密码即可。无需管理员密钥、MCP 登录或命令行。切到后台或闲置五分钟自动锁定（顶栏显示倒计时），未保存的输入会丢失。界面主题跟随管理台的昼/夜设置。解锁期间避免共享屏幕、浏览器自动化或不受信任的扩展。
4. 新增网站密码、API 密钥、SSH 私钥、GitHub Token 或其他凭据。左侧列表支持搜索（或按 `/` 聚焦）、按类型或「已共享」筛选、悬停快速复制密钥；右侧详情面板可直接查看与复制账号和密钥（明文 30 秒后自动隐藏）；新增与编辑在弹窗中进行，多行内容可粘贴或点「显示」编辑。支持分类、备注、生成、修改、删除。档案编号仅在密匣内作为检索字段，不写回档案。复制后注意系统剪贴板历史和同步。
5. 别名留空即私有。填写并确认后，别名将明文存储并允许有权调用工具的客户端查询。别名只放无敏感信息的代号。撤销共享时清空别名，已进入聊天的别名不会随之消失。

## 恢复与备份

每次修改后更新离线备份。导出文件包含版本、盐、两份封装密钥与密文。在已验证的管理域名或本机管理台点击「从备份恢复」，输入恢复码和新主密码。本机还需要管理员凭据。文件留空使用主机当前数据，选文件则完全替换为该快照，确认前检查条目数量。恢复会重建密钥、使旧证明及待处理请求失效，请保存新恢复码和新备份。旧备份仍可用原恢复码解开。主密码和恢复码同时丢失无法解密。恢复码本身不含凭据数据。

## MCP 接口

精简目录调用 `vitacore_write({"action":"vault_request","params":{"operation":"add"}})`。完整目录直接调用 `vault_request`，参数为同一 params 对象。使用普通链接适配不同客户端，无需支持原生弹窗。不要在聊天、工具参数、记忆或档案中放凭据，也不要让模型代开页面。

| operation | 参数与结果 |
| --- | --- |
| list | 仅列出已共享别名 |
| add | 取得录入链接，用户解锁并同意后打开空表单 |
| open | alias 指定共享别名，用户同意后在本人浏览器打开条目 |
| github | alias 指定 GitHub Token，用户再次确认后由浏览器向固定的 https://api.github.com/user 发送令牌验证，禁止跳转。仅回报成败 |
| status | ticket 查询 pending、claimed、completed、failed、denied 或 expired |

票据 10 分钟有效，链接片段仅用于定位请求，不授予解锁权限。每个请求最多领取一次，中途关闭可能停留在 claimed 直至过期。状态是浏览器报告，不能作为身份凭证。所有已授权 MCP 会话均可使用这五项操作。查询示例为 `vitacore_write({"action":"vault_request","params":{"operation":"list"}})`，未共享的条目不可见。无任意网址自动登录、任意转发、通用密钥注入或模型读取明文的能力。

## 运维与信任边界

- PG18 迁移 0019。按 [OAuth 部署](OAUTH.md) 设置来源和密钥。若要同时公开密匣，在隧道与 [反代](../deploy/oauth-relay.nginx.example) 同步使用白名单。只需 MCP 的部署可删去反代的 vault 块。

  ```text
  ^/(mcp|[.]well-known/oauth-(authorization-server|protected-resource(/mcp)?)|oauth/(register|authorize|token|revoke)|vault/(api|app[.]js|crypto[.]js|style[.]css)?)$
  ```
- GET /vault/api 返回 local、salt 和 revision。POST 接受同源 JSON、操作名和当前版本，除管理员 snapshot 外要求 X-Vault-Proof。initialize、snapshot、restore 要求回环管理员凭据或通过 pavo 验证的管理站 Access 会话。两个反代均丢弃外部管理员头并覆盖 X-Vault-Remote。只有管理站向 pavo 传递 Access 断言。严禁记录请求头、请求体或注入分析脚本。拒绝缓存与嵌入。独立 MCP 域名应见 local=false、owner=false，管理操作 403，未提供证明解锁 401。已登录管理域名应见 local=false、owner=true。
- Web Crypto 使用 PBKDF2-SHA256 600000 次和随机 32 字节盐，经 HKDF 分离封装密钥和访问证明。随机 256 位数据密钥由主密码派生密钥及独立恢复密钥分别封装。AES-256-GCM 使用随机 96 位 IV 和用途相关附加数据。服务端存证明的 SHA-256。证明可重放，泄露者可读取密文或覆盖数据，需立即在本机恢复换密钥。数据库或备份泄露后可能被离线猜测弱口令。必须信任提供页面的服务器、TLS 终止方与终端。
- 整份文档加密，上限 2 MiB，最多 100 个共享别名。冲突返回 409，重新解锁后核对再编辑。事件记录操作、时间、条目 UUID 和粗略设备类型或 MCP，页面显示最近 100 条。设备类型来自浏览器声明，不代表已验证身份。审计只能覆盖应用流程，无法约束已解锁且被控制的浏览器。
- 验证命令为 `PAVO_TEST_VAULT_PG=1 make test` 和 `node --test internal/vault/crypto.test.mjs`（Node 24）。数据库测试使用独立临时 schema。
