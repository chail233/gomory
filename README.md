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
| `top_k` | 每组查询条件最多返回的记忆数，必须为正整数，省略时默认为 10。修改后重启生效 |

服务仅监听本机，默认地址为 `127.0.0.1:2333`，提供两个接口。

| 接口 | 请求体 | 响应 |
| --- | --- | --- |
| `POST /push` | 原始对话文本 | `Data pushed successfully` |
| `POST /query` | JSON 数组，每个元素是一组查询条件 | JSON，包含 `memories` 和 `messages` |

查询条件里填的字段决定查询行为。

| 提供的字段 | 查询行为 |
| --- | --- |
| `subject` | 该实体的出边 |
| `object` | 该实体的入边 |
| `subject` + `relation` | 按主语和关系找宾语 |
| `object` + `relation` | 按宾语和关系找主语 |
| `subject` + `object` | 从主语指向宾语的关系 |

每组条件独立选取权重最高的前 `top_k` 条记忆。权重相同时优先返回最近更新的记忆，更新时间也相同时按边 ID 降序排列。批量查询按请求中的条件顺序拼接结果。例如，配置 `"top_k": 5` 后，一次请求包含两组条件时最多返回 10 条记忆。查询请求无需传入 `top_k`。

`relation` 用 [关系词表](internal/memory/relations.go) 里的原词，实体名支持规范名和别名。空条件、只给关系、三个字段给全，以及关系不在词表里的条件会被跳过。

```
POST /push
小林使用 Go 编写服务。

POST /query
[{"subject":"小林","relation":"使用"}]
```

查询结果里，每条记忆的 `weight` 表示记忆强度，取值范围为 0 到 1，默认值为 0.5。每条记忆通过 `SourceMessageID` 对应 `messages` 中的 `id`，同一条原文只返回一次。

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

保留旧程序并备份配置文件，替换可执行文件后沿用原启动参数和工作目录。Gomory 在启动 HTTP 服务前检查数据库版本，需要升级时自动备份。就绪检查通过后，记录新版本并恢复请求。

### 数据库升级与恢复

数据库结构版本独立于程序发布版本，保存在 SQLite 的 `PRAGMA user_version` 中。版本 1 对应当前四张表、索引和触发器。空库直接初始化。已有的未标版本库会先检查当前四张表的必要字段，再备份并登记版本。版本一致时跳过备份和迁移。数据库版本高于程序支持范围时拒绝启动，不支持降级。

升级前，Gomory 在数据目录的 `backups/` 下通过 `VACUUM INTO` 保存一份完整快照。文件名包含升级前的版本、UTC 时间和随机后缀，版本 0 表示未标版本。自动备份保留最近 3 份。每次升级尝试生成一份，跨多个版本也只生成一份。备份包含对话原文，请按数据库同等保护，长期存档请另存到其他目录。

- 备份失败时停止启动，不执行迁移。迁移脚本和版本更新在同一事务中执行，SQL 出错或外键检查失败时整批回滚。排除故障后可直接重试。
- 如果迁移已提交，之后因其他原因需要回退程序，请先停止所有访问该库的进程，保留当前数据目录。在新的空目录中将匹配旧程序的备份复制为 `gomory.db`，用旧程序指定该目录启动。恢复快照会回到升级前的状态，不含之后写入的记忆。

开发时在 [migrations](internal/storage/sqlite/migrations) 中按顺序新增 `NNNN_说明.sql`，说明使用小写英文字母、数字和下划线。文件从 `0001` 连续编号，随二进制内嵌。已发布的脚本保持不变。事务和版本号由迁移器统一管理，脚本内不要执行事务控制语句、修改 `user_version` 或执行需要事务外运行的操作。

### 测试

[cmd/gomory/integration_test.go](cmd/gomory/integration_test.go) 是端到端测试：起一个 HTTP 服务，分段写入一段长对话，再按预设测试点查询并打分。它会真实调用模型，加 `-short` 可跳过。

```sh
go test ./cmd/gomory -run TestConversationEndToEnd -v -timeout 20m
```

## 运作机理

### 写入

`Push` 接收一段对话，分四步。

1. **抽取。** 模型按关系词表抽出三元组，Go 丢掉缺字段或关系不合法的条目。
2. **收集候选。** Go 查询新事实涉及实体的全部入边和出边，统一放入 `related_memories`。每条边只出现一次，并携带 `edge_id`。
3. **决定变更。** 模型结合原文、新事实和关联记忆，一次返回边的操作 `actions` 和实体合并分组 `merges`。只有关联记忆中的边可以被替换或删除。
4. **写库。** Go 校验整份计划，在同一事务中删除或替换旧边、迁移关联边和别名、去重并新增记忆。任一步失败则整体回滚。新增和替换的记忆关联本次原文。删除、替换或合并去重使旧原文失去最后一条引用时，SQLite 会在同一事务中删除这条原文。只要还有记忆引用它，整段原文都会保留。
5. **清理孤立节点。** 事务提交前，只检查本批删除或替换的边的原端点，以及实体合并的目标节点。此时既没有入边也没有出边的候选节点会连同别名一起删除。未涉及的历史孤立节点会保留。

替换事实时，边权重置为默认值 0.5。实体合并时，迁移的边保留原权重。如果合并后多条边的主语、关系、宾语完全相同，保留其中的最大权重，原文优先采用本次替换的证据，其次采用最新证据。同一批次先替换事实，再合并去重。

例如库里已有 `小林 → 使用 → Go`，新对话抽出 `小林 → 不再使用 → Go`，模型会用后者原地更新前者。之后的查询得到「不再使用 Go」，并能追溯到这次对话。

### 查询

`Query` 不调用模型。SQLite 在同一个只读事务中先按每组条件排序并截取记忆，再查询入选记忆对应的原文，确保两者来自同一份数据库快照。`top_k` 只限制查询结果，写入时仍会收集全部关联记忆。

### 存储

| SQLite 表 | 内容 |
| --- | --- |
| `node` | 实体 |
| `edge` | 有方向的关系，含记忆强度、更新时间和来源消息 ID |
| `source_message` | 写入时的原始对话 |
| `node_alias` | 别名与规范节点的关联 |
