# Gomory

Gomory 是一个用 Go 和 SQLite 实现的 Agent 长期记忆原型。它把对话里的事实存成「主语 → 关系 → 宾语」的有向边，并保存每条边对应的原文。写入时由语言模型抽取和整理记忆，查询时由调用方提供结构化条件，Gomory 直接查图并返回证据。

## 本地运行

项目的 Go 版本要求见 [go.mod](go.mod)，当前声明为 Go 1.27。在仓库根目录执行下面的命令。

```sh
go run ./cmd/gomory
```

首次运行时，程序会在当前工作目录创建 `config.json`，然后提示填写配置并退出。文件包含三个空字符串字段。

```json
{
  "base_url": "",
  "api_key": "",
  "model": ""
}
```

| 字段 | 填写内容 |
| --- | --- |
| `base_url` | 兼容 OpenAI Chat Completions 的 API 基础地址，例如服务商提供的 `/v1` 根地址 |
| `api_key` | 该服务的 API Key |
| `model` | 该服务的模型名称 |

填好后再次运行同一命令。`Start` 会读取配置、打开当前目录的 `gomory.db`、启用 SQLite 外键、初始化表和索引，再创建模型客户端。当前 [命令入口](cmd/gomory/main.go) 完成初始化后退出，日志出现 `Gomory started` 表示这一步成功。实际调用模型发生在 `Push`。

## 运行逻辑

```mermaid
flowchart LR
    A["对话原文"] --> B["Push 抽取三元组"]
    B --> C["查候选旧边，模型判断更新和剔除"]
    C --> D["SQLite 事务保存原文、更新边和追加边"]
    D --> E["模型判断实体合并，保存别名"]
    D --> S[("SQLite 记忆图和原文")]
    E --> S
    F["Agent 提供查询条件"] --> G["Query 查询 SQLite"]
    S --> G
    G --> H["返回命中的记忆和对应原文"]
```

### 写入记忆

`Push(ctx, history)` 接收一段原始对话文本。一次写入分四步。

1. **抽取并编号。** 模型按[关系词表](internal/memory/relations.go) 抽取三元组。Go 过滤缺少字段或关系不合法的条目，把有效记忆暂存在内存里，用从 `0` 开始的数组下标编号。
2. **查候选并决定更新。** Go 用规范名或别名解析实体，批量查出与各条新记忆起点和终点分别相同的已有边。模型接收这些旧边及其 ID，以及完整的新记忆数组，返回 `updates` 和 `discarded_indices`。前者指定用哪个新记忆下标更新哪条旧边，后者指出哪些新记忆跳过独立新增，包括已用于更新、重复或缺乏长期价值的条目。Go 校验边 ID、下标和起终点匹配后才接受更新。
3. **在同一事务写库。** 保存原文，按原边 ID 更新关系、时间和来源，再追加其余新记忆。原地更新保留边 ID 和起终点，查询该边时返回更新后的关系和原文。同一有向三元组在追加时会去重。任一步写入失败都会回滚本次事务。如果更新和新增列表都为空，就跳过写入。
4. **提交后合并实体。** 查询受影响实体的入边和出边。候选至少包含两个实体时，将相关记忆和原文交给模型判断哪些名称指向同一个实体。确认合并后，边转移到保留节点，旧名称登记为别名。合并独立于前面的写入事务，因此合并失败时，已经提交的记忆仍然保留。

例如库里已有 `小林 → 使用 → Go`，新对话抽出 `小林 → 不再使用 → Go` 和 `小林 → 使用 → Python`。模型可以选择用第一条更新原来的 Go 边，并把它列入剔除数组。第二条单独新增。后续查询能分别找到「不再使用 Go」和「使用 Python」，并追溯到这次对话。

### 查询记忆

`Query(ctx, queryJSON)` 接收一个 JSON 数组，每个元素是一组独立的查询条件。Agent 可以根据自己的上下文填入实体和关系。`relation` 使用词表里的原词，实体名支持规范名和别名。

| 提供的字段 | 查询行为 |
| --- | --- |
| `subject` | 查询该实体的全部出边 |
| `object` | 查询该实体的全部入边 |
| `subject` + `relation` | 按主语和关系找宾语 |
| `object` + `relation` | 按宾语和关系找主语 |
| `subject` + `object` | 查询从主语指向宾语的所有关系 |

空条件、仅给关系、三个字段都给全，以及关系不在词表中的条件会被跳过。同一批的条件按输入顺序执行，结果依次追加。普通查询遇到未知实体名时会创建对应节点，该条件的结果为空。

查询结果包含 `memories` 和 `messages`。每条记忆通过 `SourceMessageID` 对应 `messages` 中的 `id`，同一条原文只返回一次。`time` 是边写入或更新时的 Unix 秒数。没有匹配结果时，两个字段都是空数组。下面是一个结果示例，ID 和时间以实际写入为准。

```json
{
  "memories": [
    {
      "subject": "小林",
      "relation": "使用",
      "object": "Go",
      "SourceMessageID": 1,
      "time": 1780000000
    }
  ],
  "messages": [
    {"id": 1, "content": "小林使用 Go 编写服务。"}
  ]
}
```

## 在 Go 里调用

可以在模块内通过 `gomory/internal/api` 调用服务。想完整跑一遍写入和查询时，可将下面的示例放到 `cmd/gomory/main.go`，配置好模型后再次执行 `go run ./cmd/gomory`。

```go
package main

import (
    "context"
    "encoding/json/v2"
    "fmt"
    "log"

    "gomory/internal/api"
)

func main() {
    ctx := context.Background()
    service := api.NewGomoryService()
    if err := service.Start(ctx); err != nil {
        log.Fatal(err)
    }

    if err := service.Push(ctx, "小林使用 Go 编写服务。"); err != nil {
        log.Fatal(err)
    }

    result, err := service.Query(ctx, `[{"subject":"小林","relation":"使用"}]`)
    if err != nil {
        log.Fatal(err)
    }
    data, err := json.Marshal(result)
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(string(data))
}
```

## 存储和代码入口

| SQLite 表 | 内容 |
| --- | --- |
| `node` | 图里的实体 |
| `edge` | 有方向的关系，包含起点、终点、关系、更新时间和来源消息 ID |
| `source_message` | 写入时的原始对话 |
| `node_alias` | 别名与规范节点的关联 |

- [internal/api](internal/api) 组织启动、写入、更新决策和结构化查询。
- [internal/llm](internal/llm) 提供模型客户端及抽取、更新、实体合并提示词。
- [internal/memory](internal/memory) 实现图查询、边写入和实体合并。
- [internal/storage/sqlite](internal/storage/sqlite) 初始化 SQLite 表和索引。
- [internal/graph](internal/graph) 定义实体、关系、节点和边。

执行 `go test ./...` 检查项目各包。
