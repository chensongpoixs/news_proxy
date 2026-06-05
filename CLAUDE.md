# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Build & Test

```bash
go build -o news_proxy .         # 编译
go build ./...                    # 全包编译检查
go test ./... -v                  # 全部测试（25个）
go test ./uploader/ -v            # 单包测试
go test ./uploader/ -run TestStateTracker -v  # 单测试
```

## Architecture

这是一个 Go 1.22 HTTP 代理服务，将请求转发到 llama.cpp 服务（OpenAI 兼容的 `/v1/chat/completions`），同时把请求/响应数据以 JSONL 格式存入每日归档文件，并支持自动上传到 ModelScope 数据集仓库。

**包依赖关系：** `models` ← `config`（独立）→ `logger` → `proxy` → `main` ; `uploader` → `config` → `main`

**关键模式：**
- Go 1.22 方法路由：`mux.HandleFunc("POST /api/v1/summarize", ...)`
- `config.Load()` 在文件不存在时返回 `(defaults, nil)` 而非 error — main.go 自行 `os.Stat` 判断是否需要 warn
- 所有构造函数接受所需依赖并返回 `(*Type, error)`，没有全局状态
- 线程安全通过 `sync.Mutex` 实现，不应引入第三方并发库
- JSONL 追加写入 O(1)：`os.OpenFile(..., O_APPEND|O_CREATE|O_WRONLY)`
- 上传状态文件使用原子写：先写 `.tmp` 临时文件，再 `os.Rename` 到目标路径
- 日志前缀约定：`[INFO]`、`[ERROR]`、`[FATAL]`、`[WARN]`、`[UPLOAD]`、`[GIT]`
- Git 操作日志不打印 token：检测 `oauth2:` 子串并替换为 `***`

**服务启动流程：** Load config → MkdirAll data dir → NewWriter → NewUploader(if enabled) → NewHandler → Register routes → LoggingMiddleware → ListenAndServe + signal-based graceful shutdown (10s timeout)

**5 个 API 端点：**
| 路由 | 处理器 | 说明 |
|------|--------|------|
| `POST /api/v1/summarize` | HandleSummarize | 结构化 API，验证 input 字段，转发并存储 |
| `POST /v1/chat/completions` | HandleChatCompletions | 透明代理，透传响应，同时提取并存入 JSONL |
| `GET /api/v1/health` | HandleHealth | 健康检查 |
| `GET /api/v1/records?date=YYYY-MM-DD` | HandleGetRecords | 查询 JSONL 记录（正则验证日期防穿越） |
| `POST /api/v1/upload` | MakeHandleUpload(up) | 仅当 uploader 启用时注册，手动触发上传 |

**JSONL 记录结构（`models.SummarizeRecord`）：**
`id`(int, 每日自增), `problem`, `system`, `thinking`, `solution`, `difficulty`(easy/medium/hard), `category`(文章摘要/兴趣过滤/翻译/分析研判/对话), `timestamp`(UTC), `hash`(SHA256 of problem, 64 hex chars)

**思考链解析优先级（`parseResponse`）：**
1. `reasoning_content` 字段（llama.cpp/Gemma 原生）
2. content 中的文本标记（`### 思考`/`【思考】`/`<thinking>` 等）
3. 全部归入 output

**ModelScope 上传模块（`uploader/`）：**
- 使用 `os/exec` 调用原生 `git` 命令（ModelScope 基于 Git LFS，go-git 支持不完善）
- Git URL: `https://oauth2:TOKEN@www.modelscope.cn/datasets/USER/DATASET.git`
- `Upload(ctx)` 使用 `sync.Mutex` 串行化所有 git 操作
- `StateTracker` 追踪已上传文件，JSON 文件持久化在 `work_dir/uploaded_files.json`
- 上传流程：扫描文件 → 筛选未上传 → ensureRepo(clone 或 pull) → 复制 → add → diff --cached --quiet → commit → push origin HEAD → 标记已上传
- `git diff --cached --quiet`: exit 0=无更改, exit 1=有更改。错误处理需用 `errors.As(err, &exitErr)` 而非直接类型断言，因为 `runGit` 使用 `fmt.Errorf` 包装了错误

**测试中的 git 模拟：** 用 `git init --bare` 创建本地 bare 仓库作为模拟 remote，避免网络依赖。push 使用 `HEAD` 而非硬编码分支名（兼容 master/main 差异）。
