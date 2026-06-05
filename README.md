# News Proxy — llama.cpp HTTP 代理服务开发文档

> 版本 1.1.0 | 2026-06-05 | Go 1.22

---

## 1. 项目概述

一个 Go 语言实现的 HTTP 代理服务，将客户端请求转发至 llama.cpp，并自动把请求与返回数据按 **JSONL 格式**存入**按日期归档的文件**。支持将每日数据自动上传到 [ModelScope 数据集](https://www.modelscope.cn/datasets/chensongpoixs/TechInfoAI-Multitask)。

### 核心功能

| 功能 | 说明 |
|------|------|
| 结构化 API | `POST /api/v1/summarize` 接收 {type, system, instruction, input}，返回完整记录 |
| 透明代理 | `POST /v1/chat/completions` 透传 OpenAI 兼容请求到 llama.cpp，同时提取数据存入 JSONL |
| 思考链解析 | 支持 `### 思考`/`### 输出`、`【思考】`/`【输出】`、`<thinking>`/`<output>`、llama.cpp `reasoning_content` 等多种格式 |
| JSONL 存储 | 业界标准 JSON Lines 格式（每行一个完整 JSON），按日期归档 `data/news_2026-06-05.jsonl` |
| 历史查询 | `GET /api/v1/records?date=YYYY-MM-DD` 查询指定日期记录 |
| ModelScope 上传 | 自动将 JSONL 文件通过 git 推送到 ModelScope 数据集仓库，支持启动上传、定时同步、手动触发 |
| 健康检查 | `GET /api/v1/health` |
| 优雅关闭 | SIGINT/SIGTERM → 10 秒超时等待 |
| YAML 配置 | 文件不存在时使用默认配置，仅解析失败才 Fatal |

---

## 2. 系统架构

```
Client (业务调用方)
    │  POST /api/v1/summarize
    │  POST /v1/chat/completions (透明代理)
    ▼
┌──────────────────────────────────────────────────────────────┐
│                    News Proxy (:20018)                        │
│                                                               │
│  ┌─────────────────────────────────────────────────┐         │
│  │  HTTP Handler (proxy/handler.go)                 │         │     ┌────────────────────────┐
│  │  - HandleSummarize  (结构化 API)                  │─────────┼────▶│  llama.cpp (:20002)     │
│  │  - HandleChatCompletions (透明代理)               │         │     │  /v1/chat/completions   │
│  │  - HandleHealth / HandleGetRecords               │         │     └────────────────────────┘
│  │  - MakeHandleUpload  (手动上传)                   │         │
│  └──────────────┬──────────────────────────────────┘         │
│                 │ 写入 JSONL                                    │
│  ┌──────────────▼──────────────────────────────────┐         │
│  │  Data Logger (logger/writer.go)                  │         │
│  │  - sync.Mutex 线程安全                            │         │
│  │  - 每日自增数字 ID                                │         │
│  │  - SHA256 内容哈希                                │         │
│  │  - JSONL 追加写入 (O(1))                          │         │
│  └──────────────┬──────────────────────────────────┘         │
│                 │                                              │
│  ┌──────────────▼──────────────────────────────────┐         │
│  │  data/                                           │         │
│  │  ├── news_2026-06-05.jsonl                       │         │
│  │  └── news_2026-06-06.jsonl                       │         │
│  └──────────────┬──────────────────────────────────┘         │
│                 │ 未上传文件复制                                   │
│  ┌──────────────▼──────────────────────────────────┐         │
│  │  Uploader (uploader/uploader.go)                 │         │
│  │  - StateTracker 已上传追踪                        │         │
│  │  - git clone/pull/add/commit/push                │         │
│  │  - 定时同步 + 手动触发                             │         │
│  └──────────────┬──────────────────────────────────┘         │
│                 │ git push                                     │
│                 ▼                                              │
│     ModelScope: chensongpoixs/TechInfoAI-Multitask            │
│                                                               │
│  ┌─────────────────────────────────────────────────┐         │
│  │  Config (config/config.go)                       │         │
│  │  config.yaml — Server/LlamaCPP/Storage/ModelScope │         │
│  └─────────────────────────────────────────────────┘         │
└──────────────────────────────────────────────────────────────┘
```

---

## 3. 项目目录结构

```
news_proxy/
├── main.go                   # 入口：加载配置 → 初始化 → 注册路由 → 启动服务
├── config.yaml               # 运行时配置（gitignore）
├── config.example.yaml       # 配置模板（可提交 git）
├── .gitignore
├── go.mod / go.sum
├── config/
│   └── config.go             # Config 结构定义 + Load() + DefaultConfig()
├── models/
│   └── types.go              # 全部数据结构（请求/响应/记录/API 封装）
├── proxy/
│   ├── handler.go            # 核心代理处理器 + 响应解析 + 手动上传端点
│   └── handler_test.go       # parseResponse 单元测试（8 个 case）
├── logger/
│   ├── writer.go             # JSONL 写入器（线程安全，每日 ID 自增，SHA256 哈希）
│   └── writer_test.go        # Writer 单元测试（5 个 case，含并发测试）
├── uploader/
│   ├── state.go              # 上传状态追踪器（JSON 持久化，线程安全）
│   ├── state_test.go         # StateTracker 测试（7 个 case）
│   ├── uploader.go           # ModelScope 上传器（git 操作封装）
│   ├── uploader_test.go      # Uploader 测试（5 个 case，含完整 git 流程）
├── data/                     # 运行时生成，每日 .jsonl 文件（gitignore）
│   ├── news_2026-06-05.jsonl
│   └── ...
└── modelscope_repo/          # ModelScope git 仓库本地克隆（gitignore）
    ├── uploaded_files.json   # 上传状态文件
    └── TechInfoAI-Multitask/ # 数据集仓库
```

---

## 4. 数据结构详解

### 4.1 客户端请求 `POST /api/v1/summarize`

```json
{
  "type":        "文章摘要",
  "system":      "你是资深科技产业分析师…",
  "instruction": "请根据以下信息…",
  "input":       "标题：OpenAI 宣布…"
}
```

对应 Go 类型：`models.SummarizeRequest`

### 4.2 透明代理 `POST /v1/chat/completions`

直接透传 OpenAI 兼容的 ChatCompletionRequest 到 llama.cpp，同时从 messages 中提取 system/user prompt 存入 JSONL 记录。自动根据关键词推断记录类型（兴趣过滤/文章摘要/翻译/分析研判/对话）。

### 4.3 JSONL 存储格式（每行一个完整 JSON）

```jsonl
{"id":1,"problem":"标题：GPT-5 发布…","system":"你是科技分析师…","thinking":"从三个层次提取…","solution":"1）核心事实…","difficulty":"medium","category":"文章摘要","timestamp":"2026-06-05T11:00:00.000Z","hash":"fc4f25418b13ce49a8b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0c1d2e3f4"}
{"id":2,"problem":"…","system":"…","thinking":"…","solution":"…","difficulty":"easy","category":"兴趣过滤","timestamp":"2026-06-05T11:05:00.000Z","hash":"…"}
```

对应 Go 类型：`models.SummarizeRecord`

| 字段 | 类型 | 说明 |
|------|------|------|
| `id` | int | 每日自增数字 ID |
| `problem` | string | 用户输入的问题/文章正文 |
| `system` | string | 系统提示词 |
| `thinking` | string | 思考过程（reasoning_content 或 文本标记提取） |
| `solution` | string | 最终输出 |
| `difficulty` | string | 难度推断（easy/medium/hard，基于文本长度） |
| `category` | string | 类型标签（文章摘要/兴趣过滤/翻译/分析研判/对话） |
| `timestamp` | string | ISO 8601 UTC 时间戳 |
| `hash` | string | problem 内容的 SHA256 哈希（64位 hex） |

### 4.4 统一 API 响应封装

| 接口 | 响应类型 |
|------|----------|
| `POST /api/v1/summarize` | `APIResponse` (`data` 为 `*SummarizeRecord`) |
| `POST /v1/chat/completions` | 透传 llama.cpp 响应 |
| `GET /api/v1/records` | `RecordsResponse` (`data` 为 `[]SummarizeRecord`) |
| `GET /api/v1/health` | `HealthResponse` |
| `POST /api/v1/upload` | `APIResponse` (上传文件列表) |

---

## 5. 配置文件详解

```yaml
server:
  listen: ":20018"                         # 代理监听地址

llamacpp:
  base_url: "http://221.10.121.80:20002"   # llama.cpp 服务地址
  chat_endpoint: "/v1/chat/completions"    # OpenAI 兼容 API 端点
  model: "gemma-4-31B-it-Q4_0"             # 模型名称
  temperature: 0.7
  max_tokens: 102400
  timeout: 3000                             # 超时（秒）

storage:
  data_dir: "./data"                        # JSONL 存储目录
  file_prefix: "news_"                      # 文件名前缀（news_2026-06-05.jsonl）

modelscope:
  enabled: true                             # 启用自动上传
  dataset_id: "chensongpoixs/TechInfoAI-Multitask"
  access_token: ""                          # ModelScope 访问令牌
  git_email: "chensongpoixs@163.com"
  git_user: "chensongpoixs"
  upload_interval_hours: 6                  # 定时上传间隔（0 表示仅手动）
  work_dir: "./modelscope_repo"             # 本地 git 工作目录
```

---

## 6. 响应解析策略（parseResponse）

### 解析优先级

```
1. reasoning_content（llama.cpp/Gemma 原生思考链）→ thinking=reasoning_content, output=content
2. content 中的文本标记：
   - 思考标记: ### 思考过程/【思考】/<thinking>/[THINKING] 等
   - 输出标记: ### 输出/【输出】/<output>/[OUTPUT] 等
3. 全部作为 output
```

### 测试覆盖（8 个 case）

| 测试 | 场景 |
|------|------|
| `WithThinkingAndOutput` | `### 思考过程` + `### 输出` |
| `NoMarkers` | 无标记，全部归入 output |
| `EmptyChoices` | choices 为空 |
| `OnlyThinkingMarker` | 仅有思考标记 |
| `ChineseBracketMarkers` | `【思考】` + `【输出】` |
| `OutputMarkerAtPositionZero` | 文本以 `### 输出` 开头 |
| `XMLMarkers` | `<thinking>` + `</thinking>` + `<output>` |
| `ReasoningContent` | llama.cpp Gemma 模型 reasoning_content 字段 |

---

## 7. JSONL 存储模块（logger/writer.go）

### 文件格式

- **JSONL (JSON Lines)**：每行一个完整 JSON 对象，以 `\n` 结尾
- 文件不以 `[` 开头，不以 `]` 结尾
- 每行都是独立的合法 JSON
- 追加写入 O(1)，比 JSON 数组格式效率更高

### 线程安全

- `Writer` 持有 `sync.Mutex`
- `Save()` 和 `GetRecords()` 加锁保护

### ID 自增策略

```
首次写入当天 → scanMaxNumericID() 逐行扫描文件获取最大 ID
每次 Save() → 内存计数器 +1 → 写入
进程重启后 → 重新扫描文件恢复计数器
跨天自动 → 新日期计数器归零
```

---

## 8. ModelScope 上传模块（uploader/）

### 上传流程

```
扫描 data/*.jsonl → StateTracker 筛选未上传 → git clone/pull
→ 复制文件到仓库 → git add → git commit → git push origin HEAD
→ 更新上传状态（uploaded_files.json）
```

### 触发方式

| 方式 | 说明 |
|------|------|
| 启动上传 | 服务启动后立即执行一次检查 |
| 定时同步 | 按 `upload_interval_hours` 间隔自动上传 |
| 手动触发 | `POST /api/v1/upload` |

### 上传状态追踪

- 状态文件：`<work_dir>/uploaded_files.json`
- 记录每个已上传文件名及上传时间
- 损坏文件优雅降级为空状态
- 原子写入（先写临时文件，再重命名）

### 安全设计

- Access Token 嵌入 git clone URL，不在日志中打印
- git 命令串行执行（sync.Mutex 保护）
- git clone 失败时清理残留目录
- git push 使用 `HEAD` 而非硬编码分支名

---

## 9. API 接口手册

### `POST /api/v1/summarize`

| 项目 | 内容 |
|------|------|
| Content-Type | `application/json` |
| 必填字段 | `input`（不能为空） |
| 成功响应 (200) | `{"code":0, "message":"ok", "data":{SummarizeRecord}}` |

### `POST /v1/chat/completions`

透明代理到 llama.cpp，请求和响应体格式与 OpenAI API 一致。同时自动提取信息存入 JSONL。

### `GET /api/v1/records?date=2026-06-05`

查询指定日期记录。`date` 可选，默认当天。

### `GET /api/v1/health`

`{"status":"ok", "version":"1.0.0"}`

### `POST /api/v1/upload`

手动触发 ModelScope 上传。需要 `modelscope.enabled=true`。

---

## 10. 启动方式

```bash
# 编译
go build -o news_proxy .

# 启动
./news_proxy -config config.yaml

# 前置条件：llama.cpp 服务已启动
```

启动 banner：

```
============================================
  News Proxy - llama.cpp HTTP 代理服务
============================================
  监听地址:     :20018
  llama.cpp:    http://221.10.121.80:20002/v1/chat/completions
  模型:         gemma-4-31B-it-Q4_0
  数据目录:     ./data
  ModelScope:   chensongpoixs/TechInfoAI-Multitask (自动上传已启用，间隔 6h)
============================================
```

---

## 11. 测试

```bash
go test ./... -v
```

| 包 | 测试数 | 覆盖内容 |
|----|--------|----------|
| `proxy` | 8 | 响应解析：标准分隔/无标记/空响应/纯思考/中文括号/位置0/XML标签/reasoning_content |
| `logger` | 5 | 基本读写/多条记录/10并发安全性/不存在日期查询/JSONL格式验证 |
| `uploader` | 12 | StateTracker(7)：空/标记/持久化/筛选/并发/损坏/全上传 + Uploader(5)：配置验证/无文件/跳过已上传/完整git流程/clone失败/上下文取消 |

---

## 12. 技术选型

| 组件 | 选型 | 说明 |
|------|------|------|
| 语言 | Go 1.22 | 方法路由（`"POST /path"`） |
| HTTP 框架 | `net/http` | 标准库，无第三方依赖 |
| 配置解析 | `gopkg.in/yaml.v3` | 唯一外部依赖 |
| Git 操作 | `os/exec` | 原生 git 命令，完整 LFS 支持 |
| 存储格式 | JSONL | O(1) 追加写入 |
| 并发控制 | `sync.Mutex` | 保护文件写入和 git 操作 |

---

## 13. 设计决策

1. **配置缺失不致命**：`config.yaml` 不存在时使用默认值正常启动
2. **日志写入不阻塞响应**：`Save()` 失败仅记录 log，不影响 HTTP 响应
3. **JSONL 格式**：业界标准，O(1) 追加，无需全量重写
4. **原生 git**：go-git 对 LFS 支持不完善，使用 `os/exec` 调用系统 git 确保兼容性
5. **上传状态文件**：JSON 格式，项目规模小（≤365 文件/年），无需数据库
6. **优雅关闭**：10 秒超时，不丢失进行中的请求
7. **Token 安全**：git URL 中的 access_token 从不在日志中打印
