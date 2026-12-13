# Gomory

Gomory 是一个用 Go 和 SQLite 实现的 Agent 长期记忆原型。它把对话里的事实存成「主语 → 关系 → 宾语」的有向边，并保存每条边对应的原文。写入时由语言模型抽取和整理记忆，查询时由调用方给出结构化条件，Gomory 直接查图并返回证据。

## 使用方法

直接使用编译好的程序请参见[上游部署与更新](#上游部署与更新)。从源码运行需要 Go 1.27（见 [go.mod](go.mod)）。在仓库根目录执行：

```sh
go run ./cmd/gomory
```

启动时可以分别指定端口、配置文件和数据目录。

```sh
go run ./cmd/gomory --port 8080 --config ./settings/gomory.json --data-dir ./data/gomory
```

| 参数 | 默认值 | 用途 |
| --- | --- | --- |
| `--port` | `2333` | 本机 HTTP 端口，范围为 1–65535 |
| `--config` | `./config.json` | JSON 配置文件路径 |
| `--data-dir` 或 `--data` | `.` | 存放 `gomory.db` 的目录，缺失时自动创建 |

相对路径以启动时的工作目录为准。指定数据目录不会改变配置文件位置。配置文件不存在时，程序会创建父目录和配置模板，然后退出。填好以下字段后用相同参数再次启动即可。

| 字段 | 填写内容 |
| --- | --- |
| `base_url` | 兼容 OpenAI Chat Completions 的 API 基础地址 |
| `api_key` | 该服务的 API Key |
| `model` | 模型名称 |

服务仅监听本机，默认地址为 `127.0.0.1:2333`，提供两个接口。

| 接口 | 请求体 | 响应 |
| --- | --- | --- |
| `POST /push` | 原始对话文本 | `Data pushed successfully` |
| `POST /query` | JSON 数组，每个元素是一组查询条件 | JSON，包含 `memories` 和 `messages` |

查询条件里填的字段决定查询行为。

| 提供的字段 | 查询行为 |
| --- | --- |
| `subject` | 该实体的全部出边 |
| `object` | 该实体的全部入边 |
| `subject` + `relation` | 按主语和关系找宾语 |
| `object` + `relation` | 按宾语和关系找主语 |
| `subject` + `object` | 从主语指向宾语的所有关系 |

`relation` 用 [关系词表](internal/memory/relations.go) 里的原词，实体名支持规范名和别名。空条件、只给关系、三个字段给全，以及关系不在词表里的条件会被跳过。

```
POST /push
小林使用 Go 编写服务。

POST /query
[{"subject":"小林","relation":"使用"}]
```

查询结果里，每条记忆通过 `SourceMessageID` 对应 `messages` 中的 `id`，同一条原文只返回一次。

```json
{
  "memories": [
    {"subject": "小林", "relation": "使用", "object": "Go", "SourceMessageID": 1, "time": 1780000000}
  ],
  "messages": [
    {"id": 1, "content": "小林使用 Go 编写服务。"}
  ]
}
```

### 在 Go 里调用

也可以在模块内直接调用 `gomory/internal/api`。

```go
ctx := context.Background()
service := api.NewGomoryService()
if err := service.Start(ctx); err != nil {
    log.Fatalf("Gomory startup failed (%T)", err)
}
defer service.Close()

if err := service.Push(ctx, "小林使用 Go 编写服务。"); err != nil {
    log.Fatalf("Push failed (%T)", err)
}
result, err := service.Query(ctx, `[{"subject":"小林","relation":"使用"}]`)
```

### 上游部署与更新

上游应用可以把 Gomory 作为本机子进程管理，部署时无需安装 Go 或 SQLite。

1. 从[最新正式版](https://github.com/chail233/gomory/releases/latest)下载 `gomory-linux-amd64` 或 `gomory-windows-amd64.exe`，用同一版本的 `SHA256SUMS` 核对文件。Linux 下执行 `chmod +x gomory-linux-amd64`。
2. 将程序放在上游应用的 `bin/` 目录，按上表准备配置文件。启动子进程时，建议通过 `--config` 和 `--data-dir` 传入绝对路径。接入已有数据库时，指定原 `gomory.db` 所在目录。
3. 向 `http://127.0.0.1:<端口>/query` 发送请求体为 `[]` 的 POST 请求，收到 HTTP 200 后再转发业务请求。上游退出时一并停止子进程。

上游可从[最新正式版 API](https://api.github.com/repos/chail233/gomory/releases/latest) 读取 `tag_name`，与本地记录的版本比较。发现新版本时，先下载并校验对应平台的文件，再暂停新请求，等在途请求完成后停止旧进程。

备份配置文件和数据目录并保留旧程序，替换可执行文件后沿用原启动参数和工作目录。就绪检查通过后，记录新版本并恢复请求。若启动失败，停止新进程，恢复旧程序和备份后再启动。

### 测试

[cmd/gomory/integration_test.go](cmd/gomory/integration_test.go) 是端到端测试：起一个 HTTP 服务，分段写入一段长对话，再按预设测试点查询并打分。它会真实调用模型，加 `-short` 可跳过。

```sh
go test ./cmd/gomory -run TestConversationEndToEnd -v -timeout 20m
```

## 运作机理

### 写入

`Push` 接收一段对话，分四步。

1. **抽取。** 模型按关系词表抽出三元组，Go 丢掉缺字段或关系不合法的条目。
2. **决定更新。** Go 仍按新记忆的起点和终点匹配已有边。模型结合对话原文、新事实和候选边，一次给出新增、替换、删除或忽略动作。替换可以同时改变主语、关系和宾语。未列出的旧边保持不变，未列出的新事实不写入。
3. **写库。** Go 校验动作，只有本次候选边能被替换或删除。所有变更在同一事务中执行，失败则整体回滚。新增和替换的记忆关联本次原文，删除只移除对应的边，保留原文。
4. **合并实体。** 查询受影响实体的入边和出边，让模型判断哪些名称指向同一个对象。确认后边转移到保留节点，旧名称登记为别名。

例如库里已有 `小林 → 使用 → Go`，新对话抽出 `小林 → 不再使用 → Go`，模型会用后者原地更新前者。之后的查询得到「不再使用 Go」，并能追溯到这次对话。

### 查询

`Query` 不调用模型。它按条件直接查 SQLite，命中的记忆连同对应原文一起返回。

### 存储

| SQLite 表 | 内容 |
| --- | --- |
| `node` | 实体 |
| `edge` | 有方向的关系，含更新时间和来源消息 ID |
| `source_message` | 写入时的原始对话 |
| `node_alias` | 别名与规范节点的关联 |
