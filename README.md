# aasmodel

一个无 GUI 的高性能 OpenAI 兼容代理：把多个“真实模型/上游”随机映射成一个“虚拟模型名”，并提供本地 API Key 生成与校验。

## 特性

- **模型别名（Alias）**：客户端只用一个 `model` 名称；服务端按权重随机选择上游与真实模型。
- **OpenAI 兼容转发**：转发任意 `/v1/*` 请求（常见的 `chat/completions`、`embeddings`、`responses` 等都可用）。
- **本地 API Key**：为你的代理生成/吊销 Key（无 GUI），可为 Key 设置余额；客户端用 `Authorization: Bearer <key>` 访问。
- **按用量计费（可选）**：可为每个 alias 设置 `price_per_1k_tokens`，服务端按上游响应里的 `usage` 扣费（余额不足会扣成负数；流式会在结束后扣费）。
- **高性能**：Go 原生 `net/http`，连接复用，流式响应可透传（可选改写 stream 中的 `model` 字段）。

## 快速开始

1) 初始化配置与 Key：

```powershell
go run . init
go run . key create --name "local-dev" --balance 100000
```

2) 设置上游 Key（示例：OpenAI）：

```powershell
$env:OPENAI_API_KEY="YOUR_OPENAI_KEY"
```

3) 启动代理：

```powershell
go run . serve
```

4) 测试（用你的代理 Key）：

```powershell
$env:AASMODEL_KEY="打印出来的 key"
curl http://127.0.0.1:8080/v1/chat/completions `
  -H "Authorization: Bearer $env:AASMODEL_KEY" `
  -H "Content-Type: application/json" `
  -d "{\"model\":\"alias-default\",\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}]}"
```

## 配置说明（`config.json`）

- `listen`: 监听地址，例如 `127.0.0.1:8080`
- `keys_file`: 本地 API Key 存储文件路径，例如 `keys.json`
- `require_key`: 是否强制校验客户端 Key
- `default_upstream`: 当请求不走 alias 时转发到哪个上游（默认 `openai`）
- `allow_passthrough_models`: `true` 时允许直接传 `model`（不在 `aliases` 里）并走 `default_upstream`
- `default_price_per_1k_tokens`: 非 alias（透传）请求的默认价格（可选）
- `upstreams`: 上游集合（OpenAI 兼容）
- `groups`: 模型组名 -> 目标列表（上游 + 真实模型 + 权重），用于复用
- `aliases`: 虚拟模型名 -> `{ group, targets, price_per_1k_tokens }`（其中 `targets` 会和 `group` 合并）

初始化会生成可直接改的示例配置。

示例：定义一个组，并让 `alias-default` 使用它（权重 1:3），同时设定价格：

```json
{
  "groups": {
    "mix": [
      { "upstream": "openai", "model": "gpt-4o-mini", "weight": 1 },
      { "upstream": "other", "model": "gpt-4o", "weight": 3 }
    ]
  },
  "aliases": {
    "alias-default": { "group": "mix", "price_per_1k_tokens": 50 }
  }
}
```
