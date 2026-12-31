# 配置与部署

[返回首页](../README.md) · [Go 接入](#go-接入) · [配置参数](#配置参数) · [命令行](#命令行) · [查询结果](#查询结果) · [升级与恢复](#数据库升级与恢复) · [开发与测试](#开发与测试)

## Go 接入

用 `g := gomory.New()` 创建实例，选择一种方式启动。启动成功后复用该实例，退出时调用 `g.Close()`。

| 启动方式 | 配置和数据 |
| --- | --- |
| `g.Start(ctx)` | 当前工作目录下的 `config.json` 和 `gomory.db` |
| `g.StartWithPaths(ctx, configPath, dataDir)` | 指定配置文件和存放 `gomory.db` 的目录 |
| `g.StartWithConfig(ctx, dataDir, config)` | 内置模型客户端，使用 `gomory.Config` |
| `g.StartWithModel(ctx, dataDir, model)` | 注入模型，使用默认记忆参数，跳过配置文件 |
| `g.StartWithModelAndConfig(ctx, dataDir, model, cfg)` | 注入模型，使用 `gomory.GomoryConfig` |

需要同时提供 HTTP 接口时，可以将 `g.Handler()` 挂到自己的 HTTP 服务器。建议由同一个实例负责同一数据库的写入和清理。

### 直接传入配置

从 v1.3.1 起，内置客户端和自定义模型都可以直接接收配置结构体，无需读写 `config.json`。

先用 `gomory.DefaultGomoryConfig()` 取得与文件配置一致的[默认记忆参数](#配置参数)，再按需修改。使用自定义模型时，将配置和模型一起传入。

```go
cfg := gomory.DefaultGomoryConfig()
cfg.TopK = 5
cfg.ForgettingEnabled = false

g := gomory.New()
if err := g.StartWithModelAndConfig(ctx, "./data", model, cfg); err != nil {
    return err
}
defer g.Close()
```

使用内置客户端时，将上例的启动调用换成以下代码，复用同一份 `cfg`。

```go
if err := g.StartWithConfig(ctx, "./data", gomory.Config{
    BaseURL:      baseURL,
    APIKey:       apiKey,
    Model:        modelName,
    GomoryConfig: cfg,
}); err != nil {
    return err
}
```

配置在启动时按值复制。直接写 `gomory.GomoryConfig{}` 时，只有 `TopK`、`HalfLifeDays` 和 `ForgettingIntervalHours` 为零时会补入默认值。其余字段保留传入的值，因此空结构体会关闭增强、衰减和自动遗忘。

### 自定义模型

让模型客户端实现 `gomory.Completer`，方法签名如下。

```go
CompleteMessages(ctx context.Context, messages []gomory.Message) (string, error)
```

按顺序传递消息的 `Role` 和 `Content`，返回模型按提示生成的 JSON 文本。并发写入时，客户端须支持并发调用。[外部调用测试](../gomory_test.go)提供了一个模拟模型示例。

`StartWithModel` 仍使用默认参数，启动时和之后每隔 24 小时执行自动遗忘。如需关闭，请用 `StartWithModelAndConfig` 并设置 `cfg.ForgettingEnabled = false`。

## 配置参数

文件配置示例见[准备配置](../README.md#准备配置)。文件不存在时，程序会生成模板并返回错误。填好必填项后重新启动。修改配置也需要重启。

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `base_url` | 必填 | 兼容 OpenAI Chat Completions 的基础地址，包含所需的版本前缀 |
| `api_key` | 必填 | 模型服务的密钥 |
| `model` | 必填 | 模型名称 |
| `top_k` | `10` | 每组查询的返回上限，正整数 |
| `reinforcement_rate` | `0.1` | 每次增强补足剩余权重的比例，范围 0 到 1，0 关闭增强 |
| `decay_enabled` | `true` | 按时间衰减。关闭后也暂停自动遗忘 |
| `half_life_days` | `30` | 半衰期天数，正数，支持小数 |
| `forgetting_enabled` | `true` | 启动和定时执行[自动遗忘](memory.md#自动遗忘) |
| `forgetting_threshold` | `0.05` | 删除权重低于此值的记忆，范围为 [0, 0.5)，0 关闭阈值清理 |
| `max_memories` | `0` | 每轮清理后全库最多保留的记忆条数，非负整数，0 不限量 |
| `forgetting_interval_hours` | `24` | 两轮定时清理之间的小时数，正数，支持小数 |

## 命令行

```sh
go run ./cmd/gomory --port 8080 --config ./settings/gomory.json --data-dir ./data/gomory
```

| 参数 | 默认值 | 用途 |
| --- | --- | --- |
| `--port` | `2333` | 本机 HTTP 端口，范围为 1–65535 |
| `--config` | `./config.json` | JSON 配置文件路径 |
| `--data-dir` 或 `--data` | `.` | 存放 `gomory.db` 的目录，缺失时自动创建 |
| `--export` | 不导出 | 用 `--export graph.html` 导出可离线查看的交互式知识图谱后退出 |
| `--shutdown-timeout` | `30s` | 停止时等待在途请求完成的最长时间 |
| `--shutdown-on-stdin-close` | `false` | 父进程关闭标准输入后退出 |

相对路径以启动时的工作目录为准。`--data-dir` 不改变配置文件位置。

### 导出离线图谱

从 v1.3.2 起，Go 项目可以直接调用 `gomory.ExportHTML`，无需创建实例或配置模型。第二个参数是存放 `gomory.db` 的目录，第三个参数是输出文件路径。

```go
if err := gomory.ExportHTML(ctx, "./data", "graph.html"); err != nil {
    return err
}
```

也可以在仓库根目录运行以下命令。使用编译好的程序时，将 `go run ./cmd/gomory` 换成可执行文件路径。

```sh
go run ./cmd/gomory --data-dir ./data --export graph.html
```

两种方式都只读访问已有数据库，数据库结构版本须与程序匹配。导出不会调用模型、执行迁移或触发自动遗忘。用浏览器打开 `graph.html` 即可离线查看图谱。文件包含实体、别名和关系，不包含对话原文。

## HTTP 接口

CLI 默认监听 `127.0.0.1:2333`，每个请求体上限为 5 MiB。[请求示例](../README.md#运行-http-服务)

| 接口 | 请求体 | 响应 |
| --- | --- | --- |
| `POST /push` | 原始对话文本 | `Data pushed successfully` |
| `POST /query` | JSON 数组，每个元素是一组查询条件 | JSON，包含 `memories` 和 `messages` |

### 查询结果

每组条件独立选取权重最高的前 `top_k` 条记忆。权重相同时优先返回最近更新的记忆，更新时间也相同时按边 ID 降序排列。批量查询按请求中的条件顺序拼接结果。例如，配置 `"top_k": 5` 后，一次请求包含两组条件时最多返回 10 条记忆。查询请求无需传入 `top_k`。

同一条记忆可能命中多组条件，在结果中重复出现。支持的条件组合见[查询规则](../README.md#查询规则)。

查询结果里，`weight` 是查询时的实际记忆强度，范围为 0 到 1，新记忆的初始值为 0.5。`time` 是事实内容的更新时间，单位为 Unix 秒。每条记忆通过 `SourceMessageID` 对应 `messages` 中的 `id`，同一条原文只返回一次。

```json
{
  "memories": [
    {"subject": "小林", "relation": "使用", "object": "Go", "weight": 0.5, "SourceMessageID": 1, "time": 1780000000}
  ],
  "messages": [
    {"id": 1, "content": "小林使用 Go 编写服务。"}
  ]
}
```

## 上游部署与更新

上游应用可以把 Gomory 作为本机子进程管理，部署时无需安装 Go 或 SQLite。

1. 从[最新正式版](https://github.com/chail233/gomory/releases/latest)下载 `gomory-linux-amd64` 或 `gomory-windows-amd64.exe`，用同一版本的 `SHA256SUMS` 核对文件。Linux 下执行 `chmod +x gomory-linux-amd64`。
2. 将程序放在上游应用的 `bin/` 目录，按[配置参数](#配置参数)准备配置文件。启动子进程时，建议通过 `--config` 和 `--data-dir` 传入绝对路径。接入已有数据库时，指定原 `gomory.db` 所在目录。
3. 向 `http://127.0.0.1:<端口>/query` 发送请求体为 `[]` 的 POST 请求，收到 HTTP 200 后再转发业务请求。上游退出时一并停止子进程。

上游可从[最新正式版 API](https://api.github.com/repos/chail233/gomory/releases/latest) 读取 `tag_name`，与本地记录的版本比较。发现新版本时，先下载并校验对应平台的文件，再暂停新请求，等在途请求完成后停止旧进程。

保留旧程序并备份配置文件，替换可执行文件后沿用原启动参数和工作目录。Gomory 在启动 HTTP 服务前检查数据库版本，需要升级时自动备份。就绪检查通过后，记录新版本并恢复请求。

## 数据库升级与恢复

数据库结构版本独立于程序发布版本，保存在 SQLite 的 `PRAGMA user_version` 中。版本 1 对应四张基础表、索引和触发器。版本 2 增加边权和权重更新时间，已有记忆从迁移时刻开始衰减。版本 3 增加实体类型。空库直接初始化。已有的未标版本库会先检查当前四张表的必要字段，再备份并登记版本。版本一致时跳过备份和迁移。数据库版本高于程序支持范围时拒绝启动，不支持降级。

升级前，Gomory 在数据目录的 `backups/` 下通过 `VACUUM INTO` 保存一份完整快照。文件名包含升级前的版本、UTC 时间和随机后缀，版本 0 表示未标版本。自动备份保留最近 3 份。每次升级尝试生成一份，跨多个版本也只生成一份。备份包含对话原文，请按数据库同等保护，长期存档请另存到其他目录。

- 备份失败时停止启动，不执行迁移。迁移脚本和版本更新在同一事务中执行，SQL 出错或外键检查失败时整批回滚。排除故障后可直接重试。
- 如果迁移已提交，之后因其他原因需要回退程序，请先停止所有访问该库的进程，保留当前数据目录。在新的空目录中将匹配旧程序的备份复制为 `gomory.db`，用旧程序指定该目录启动。恢复快照会回到升级前的状态，不含之后写入的记忆。

## 开发与测试

开发时在 [migrations](../internal/storage/sqlite/migrations) 中按顺序新增 `NNNN_说明.sql`，说明使用小写英文字母、数字和下划线。文件从 `0001` 连续编号，随二进制内嵌。已发布的脚本保持不变。事务和版本号由迁移器统一管理，脚本内不要执行事务控制语句、修改 `user_version` 或执行需要事务外运行的操作。

在仓库根目录运行 `go test -short ./...` 可以执行全部离线测试，无需模型配置。

| 命令 | 范围 |
| --- | --- |
| `go test ./internal/...` | 各包的单元测试和 SQLite 迁移测试 |
| `go test ./tests/integration/...` | 服务、记忆图谱与 SQLite 的协作，包括并发写入、回滚和定时清理 |
| `go test -short ./tests/e2e/...` | 使用本地模拟模型验证 HTTP 接口，并构建命令行程序验证 HTML 导出 |

真实模型测试会读取仓库根目录的 `config.json` 并向配置的服务发送测试对话，可能产生费用。可用 `go test -v -count=1 -timeout 20m ./tests/e2e -run '^TestConversationEndToEnd$'` 单独运行。不加 `-short` 运行全套测试时，存在该配置文件也会触发真实模型调用。
