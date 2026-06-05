# News Proxy — llama.cpp HTTP 代理服务开发文档

> 版本 1.0.0 | 2026-06-05 | Go 1.22

---

## 1. 项目概述

一个 Go 语言实现的 HTTP 代理服务，将客户端的文章摘要请求转发至 llama.cpp，并自动把请求与返回数据按统一格式存入 **按日期归档的 JSON 文件**。

### 核心功能

| 功能 | 说明 |
|------|------|
| 请求代理 | 接收 `/api/v1/summarize`，构建 Chat Completion 请求并转发到 llama.cpp |
| 智能解析 | 自动识别 `### 思考`/`### 输出`、`【思考】`/`【输出】`、`<thinking>`/`<output>` 等标记，分离思考过程与最终输出 |
| 日志归档 | 每条记录自动写入 `data/YYYY-MM-DD.json`（JSON 数组），支持跨天自动切换 |
| 历史查询 | 通过日期参数查询已存储的任意一天记录 |
| 健康检查 | `/api/v1/health` 返回服务状态 |
| 优雅关闭 | 监听 SIGINT/SIGTERM，10 秒超时等待现有请求完成 |
| YAML 配置 | 文件不存在时自动使用默认配置，仅解析失败才 Fatal |

---

## 2. 系统架构

```
Client (业务调用方)
    │  POST /api/v1/summarize
    ▼
┌──────────────────────────────────────────┐
│              News Proxy (:9090)           │
│                                           │
│  ┌─────────────────────────────────┐     │
│  │  HTTP Handler (proxy/handler.go) │     │     ┌─────────────────────────┐
│  │  - HandleSummarize              │─────┼────▶│  llama.cpp (:20002)      │
│  │  - HandleHealth                 │     │     │  POST /v1/chat/completions│
│  │  - HandleGetRecords             │     │     └─────────────────────────┘
│  └──────────────┬──────────────────┘     │
│                 │ 写入                     │
│  ┌──────────────▼──────────────────┐     │
│  │  Data Logger (logger/writer.go) │     │
│  │  - 互斥锁保证线程安全              │     │
│  │  - 每日自增 ID                   │     │
│  │  - JSON 数组格式存储              │     │
│  └──────────────┬──────────────────┘     │
│                 │                         │
│  ┌──────────────▼──────────────────┐     │
│  │  data/                          │     │
│  │  ├── 2026-06-05.json            │     │
│  │  ├── 2026-06-06.json            │     │
│  │  └── ...                        │     │
│  └─────────────────────────────────┘     │
│                                           │
│  ┌─────────────────────────────────┐     │
│  │  Config (config/config.go)      │     │
│  │  config.yaml -- 运行时配置       │     │
│  └─────────────────────────────────┘     │
└──────────────────────────────────────────┘
```

### 核心数据流

```
1. Client → POST /api/v1/summarize {type, system, instruction, input}
2. Handler: 组装 ChatCompletionRequest (system message + user message)
3. Handler: HTTP POST → llama.cpp /v1/chat/completions
4. llama.cpp → ChatCompletionResponse (choices[0].message.content)
5. Handler: parseResponse() 从 content 中提取 thinking + output
6. Handler: 组装 SummarizeRecord → logger.Writer.Save(record)
7. Writer: readDayFile → append record → writeDayFile (mutex 保护)
8. Handler: 返回 APIResponse {code: 0, data: SummarizeRecord}
```

---

## 3. 项目目录结构

```
news_proxy/
├── main.go                   # 入口：加载配置 → 初始化 → 注册路由 → 启动服务
├── config.yaml               # 运行时配置（gitignore，模板见 config.example.yaml）
├── config.example.yaml       # 配置模板（可提交 git）
├── DESIGN.md                 # 本文档
├── .gitignore
├── go.mod / go.sum
├── config/
│   └── config.go             # Config 结构定义 + Load(路径) + DefaultConfig()
├── models/
│   └── types.go              # 全部数据结构（请求/响应/记录/API 封装）
├── proxy/
│   ├── handler.go            # 核心代理处理器 + 响应解析 + 路由处理
│   └── handler_test.go       # parseResponse 单元测试（7 个 case）
├── logger/
│   ├── writer.go             # 每日 JSON 文件写入器（线程安全，ID 自增）
│   └── writer_test.go        # Writer 单元测试（4 个 case，含并发测试）
└── data/                     # 运行时生成，每日一个 .json 文件（gitignore）
    ├── 2026-06-05.json
    └── ...
```

 启动方式

  # 编译
  go build -o news_proxy .

  # 启动（需先启动 llama.cpp 服务）
  ./news_proxy -config config.yaml


---

## 4. 数据结构详解

### 4.1 客户端请求 `POST /api/v1/summarize`

```json
{
  "type":        "文章摘要",           // 可选，记录用途标签
  "system":      "你是资深科技产业分析师…", // 可选，system prompt
  "instruction": "请根据以下信息…",       // 可选，指令部分
  "input":       "标题：OpenAI 宣布…"    // 必填，待分析的正文
}
```

对应 Go 类型：`models.SummarizeRequest`

### 4.2 转发到 llama.cpp 的请求 `POST /v1/chat/completions`

```json
{
  "model":       "qwen2.5-7b-instruct",
  "messages": [
    {"role": "system", "content": "<system>"},
    {"role": "user",   "content": "<instruction>\n\n<input>"}
  ],
  "temperature": 0.7,
  "max_tokens":  2048
}
```

- `system` 不为空时才添加 system message
- `instruction` 和 `input` 用 `\n\n` 拼接为 user message 的 content
- 对应 Go 类型：`models.ChatCompletionRequest`

### 4.3 llama.cpp 响应

```json
{
  "id":      "chatcmpl-xxx",
  "object":  "chat.completion",
  "created": 1718123456,
  "model":   "qwen2.5-7b-instruct",
  "choices": [
    {
      "index":   0,
      "message": {"role": "assistant", "content": "### 思考过程\n…\n### 输出\n…"}
    }
  ],
  "usage": {"prompt_tokens": 100, "completion_tokens": 400, "total_tokens": 500}
}
```

对应 Go 类型：`models.ChatCompletionResponse`

### 4.4 存储与返回的完整记录

```json
{
  "id":          3,
  "type":        "文章摘要",
  "system":      "你是资深科技产业分析师…",
  "instruction": "请根据以下信息…",
  "input":       "标题：OpenAI 宣布 GPT-5…",
  "thinking":    "### 信息提取\n从标题和正文中提取三个层次…",
  "output":      "1）核心事实与产业背景\nOpenAI 正式发布 GPT-5…",
  "created_at":  "2026-06-05T15:30:00Z"
}
```

对应 Go 类型：`models.SummarizeRecord`

### 4.5 统一 API 响应封装

| 接口 | 响应类型 |
|------|----------|
| `POST /api/v1/summarize` | `APIResponse` (`data` 为 `*SummarizeRecord`) |
| `GET /api/v1/records` | `RecordsResponse` (`data` 为 `[]SummarizeRecord`) |
| `GET /api/v1/health` | `HealthResponse` (`status` + `version`) |

---

## 5. 配置文件详解

### config.yaml / config.example.yaml

```yaml
server:
  listen: ":9090"                        # 代理监听地址，支持 :port 或 ip:port

llamacpp:
  base_url:      "http://127.0.0.1:20002" # llama.cpp 服务地址（不含尾部斜杠）
  chat_endpoint: "/v1/chat/completions"  # OpenAI 兼容 API 路径
  model:         "qwen2.5-7b-instruct"   # 转发时使用的模型名
  temperature:   0.7
  max_tokens:    2048
  timeout:       120                     # HTTP 客户端超时（秒）

storage:
  data_dir:   "./data"                   # 每日 JSON 文件存储目录
  file_prefix: ""                        # 文件名前缀（可选，如 "news_"→news_2026-06-05.json）
```

### 配置加载逻辑（config/config.go）

```
Load(path)
  ├── cfg = DefaultConfig()                       // 1. 填充全部默认值
  ├── os.ReadFile(path)
  │     ├── 文件不存在 → 返回 (cfg, nil)            // 2a. 使用默认配置
  │     └── 读取失败   → 返回 (nil, error)          // 2b. 致命错误
  └── yaml.Unmarshal(data, cfg)                   // 3. YAML 覆盖默认值
        ├── 解析成功 → 返回 (cfg, nil)
        └── 解析失败 → 返回 (nil, error)
```

**关键设计**：文件不存在不是错误——此时 `Load()` 返回 `(defaults, nil)`。`main.go` 自行 `os.Stat` 判断是否需要打印 WARN 提示。

---

## 6. 响应解析策略（parseResponse）

`parseResponse` 从 llama.cpp 返回的完整文本中提取 `thinking` 和 `output` 两个字段。

### 支持的标记格式

| 类别 | 思考标记（优先级从高到低） | 输出标记（优先级从高到低） |
|------|--------------------------|--------------------------|
| Markdown 标题 | `### 思考过程`, `### 思考`, `### 分析过程`, `### 推理`, `### 分析` | `### 输出`, `### 正文`, `### 结果`, `### 回答` |
| 中文括号 | `【思考过程】`, `【思考】` | `【输出】`, `【正文】` |
| XML/自定义 | `<thinking>`, `[THINKING]` | `<output>`, `[OUTPUT]` |

### 解析逻辑

```
fullText = choices[0].message.content

1. 在 thinkingMarkers 中按优先级查找 → 记录 thinkingEnd
2. 在 outputMarkers 中按优先级查找 → 记录 outputStart + outputMarkerLen
3. 判断：
   ├── 两者都找到 且 outputStart > thinkingEnd
   │     → thinking = [thinkingEnd : outputStart)
   │     → output   = [outputStart+markerLen : ]
   ├── 仅找到思考标记
   │     → thinking = [thinkingEnd : ]
   │     → output   = thinking（复制）
   ├── 仅找到输出标记
   │     → output   = [outputStart+markerLen : ]
   │     → thinking = ""
   └── 都没找到
         → output   = fullText
         → thinking = ""
4. cleanXMLTags() 清理残留的 </thinking>, </output>, [/THINKING], [/OUTPUT] 标签
```

### 测试覆盖（7 个 case）

| 测试 | 场景 |
|------|------|
| `WithThinkingAndOutput` | `### 思考过程` + `### 输出` 标准分隔 |
| `NoMarkers` | 无任何标记，全部归入 output |
| `EmptyChoices` | choices 为空数组 |
| `OnlyThinkingMarker` | 仅有 `### 分析`，thinking=output |
| `ChineseBracketMarkers` | `【思考】` + `【输出】` |
| `OutputMarkerAtPositionZero` | 文本以 `### 输出` 开头 |
| `XMLMarkers` | `<thinking>` + `</thinking>` + `<output>`，验证闭合标签清理 |

---

## 7. 日志存储模块（logger/writer.go）

### 文件格式

每日一个 JSON 文件，内容为 `SummarizeRecord` 数组：

```json
[
  {
    "id": 1,
    "type": "文章摘要",
    "system": "...",
    "instruction": "...",
    "input": "...",
    "thinking": "...",
    "output": "...",
    "created_at": "2026-06-05T10:00:00Z"
  },
  {
    "id": 2,
    "type": "文章摘要",
    ...
  }
]
```

### 线程安全

- `Writer` 持有 `sync.Mutex`
- `Save()` 和 `GetRecords()` 均在首行 `Lock()`、`defer Unlock()`
- 10 并发写入测试通过，ID 不重复

### ID 自增策略

```
record.ID = max(内存计数器[dateStr], 文件中已有最大 ID) + 1
内存计数器[dateStr] = record.ID
```

- 同一进程内：内存计数器保证连续
- 进程重启后：从文件中回读最大 ID，继续自增
- 跨天自动从 1 开始（新日期计数器归零 + 新文件为空）

### 性能说明

当前实现每次 `Save()` 执行 **读文件 → 解析 JSON → 追加 → 序列化 → 写回**。对于每日数百条记录的场景（文章摘要场景）性能足够。若未来单日记录量极大，可考虑 `jsonlines` 追加模式。

---

## 8. API 接口手册

### `POST /api/v1/summarize`

提交文章摘要请求。

| 项目 | 内容 |
|------|------|
| Content-Type | `application/json` |
| 必填字段 | `input`（不能为空或全空白） |
| 成功响应 (200) | `{"code":0, "message":"ok", "data":{SummarizeRecord}}` |
| 参数错误 (400) | `{"code":-1, "message":"..."}` |
| 代理失败 (500) | `{"code":-1, "message":"forward to llama.cpp failed: ..."}` |

### `GET /api/v1/health`

健康检查。

| 项目 | 内容 |
|------|------|
| 响应 (200) | `{"status":"ok", "version":"1.0.0"}` |

### `GET /api/v1/records?date=2026-06-05`

查询指定日期（或当天）的历史记录。

| 项目 | 内容 |
|------|------|
| 参数 `date` | 可选，格式 `YYYY-MM-DD`，默认当天 |
| 格式错误 (400) | `{"code":-1, "message":"invalid date format, expected YYYY-MM-DD"}` |
| 成功 (200) | `{"code":0, "message":"ok", "data":[...]}`（数组，无记录时为空） |

---

## 9. 启动方式

```bash
# 编译（需要 Go 1.22+）
go build -o news_proxy .

# 使用默认配置启动（config.yaml 不存在也正常启动）
./news_proxy

# 指定配置文件
./news_proxy -config /path/to/custom.yaml

# 前置条件：llama.cpp 服务已启动
# 默认期待 http://127.0.0.1:20002/v1/chat/completions
```

启动 banner 示例：

```
============================================
  News Proxy - llama.cpp HTTP 代理服务
============================================
  监听地址:     :9090
  llama.cpp:    http://127.0.0.1:8080/v1/chat/completions
  模型:         qwen2.5-7b-instruct
  数据目录:     ./data
============================================
2026/06/05 18:10:00 [INFO] 服务启动于 :9090
```

---

## 10. 技术选型

| 组件 | 选型 | 说明 |
|------|------|------|
| 语言 | Go 1.22 | 利用标准库方法路由（`"POST /path"`） |
| HTTP 框架 | `net/http` | 标准库 Go 1.22 ServeMux，无第三方依赖 |
| HTTP 客户端 | `net/http` | 配置超时，代理转发 |
| 配置解析 | `gopkg.in/yaml.v3` | 唯一外部依赖 |
| JSON | `encoding/json` | 标准库 |
| 并发控制 | `sync.Mutex` | 保护文件读写 |
| 优雅关闭 | `http.Server.Shutdown()` | 10 秒超时等待 |

---

## 11. 测试

```bash
go test ./... -v
```

| 包 | 测试数 | 覆盖内容 |
|----|--------|----------|
| `proxy` | 7 | 响应解析：标准分隔/无标记/空响应/纯思考/中文括号/位置0/XML标签 |
| `logger` | 4 | 基本读写/多条记录/10并发安全性/不存在日期查询 |

---

## 12. 设计决策与注意事项

1. **配置缺失不致命**：`config.yaml` 不存在时使用默认值正常启动，仅在 YAML 格式错误时报 Fatal。方便首次部署和一键启动。
2. **日志写入不阻塞响应**：`Save()` 失败仅记录 `log.Printf`，不影响 HTTP 响应。
3. **响应解析尽力而为**：无法识别分隔标记时，全部内容作为 output，thinking 留空——不丢数据。
4. **方法过滤双保险**：Go 1.22 路由模式已过滤 HTTP 方法，handler 内同时保留手动检查（defense-in-depth）。
5. **日期格式严格校验**：`/api/v1/records?date=xxx` 使用正则 `^\d{4}-\d{2}-\d{2}$` 验证，防止路径穿越。
6. **优雅关闭**：收到 SIGINT/SIGTERM 后，`http.Server.Shutdown()` 等待现有请求完成（最多 10 秒），然后退出。
