# Gomory

Gomory 是用 Go 和 SQLite 实现的 Agent 长期记忆库。写入对话时，模型从原文中提取事实，例如「小林 → 使用 → Go」。查询时，Gomory 直接从本地数据库返回相关记忆和对话原文，无需调用模型。

[作为 Go 库使用](#作为-go-库使用) · [运行 HTTP 服务](#运行-http-服务) · [查询规则](#查询规则) · [配置与部署](docs/usage.md) · [记忆机制](docs/memory.md)

## 准备配置

在程序的工作目录创建 `config.json`，填入兼容 OpenAI Chat Completions 的服务地址、密钥和模型名。Go 项目也可以[直接传入配置结构体](docs/usage.md#直接传入配置)，支持内置和自定义模型。

```json
{
  "base_url": "https://example.com/v1",
  "api_key": "YOUR_API_KEY",
  "model": "YOUR_MODEL",
  "forgetting_enabled": false
}
```

> **自动遗忘默认开启。** 启动时及之后每隔 24 小时，Gomory 会永久删除弱记忆及不再被引用的原文。上例关闭了[自动遗忘](docs/memory.md#自动遗忘)，方便试用。

## 作为 Go 库使用

在 Go 1.27 项目的模块目录执行以下命令。

```sh
go get github.com/chail233/gomory@v1.3.1
```

把以下示例保存为 `main.go`，在 `config.json` 所在目录执行 `go run main.go`。

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/chail233/gomory"
)

func main() {
	ctx := context.Background()
	g := gomory.New()
	if err := g.Start(ctx); err != nil {
		log.Fatal(err)
	}
	defer g.Close()

	if err := g.Push(ctx, "小林使用 Go 编写服务。"); err != nil {
		log.Print(err)
		return
	}
	result, err := g.Query(ctx, `[{"subject":"小林","relation":"使用"}]`)
	if err != nil {
		log.Print(err)
		return
	}
	for _, m := range result.Memories {
		fmt.Println(m.Subject, m.Relation, m.Object)
	}
}
```

`Start` 默认使用当前目录的 `config.json` 和 `gomory.db`。同一数据库建议复用一个实例。指定路径、注入模型或复用 `g.Handler()` 见 [Go 接入](docs/usage.md#go-接入)。

## 运行 HTTP 服务

从[最新正式版](https://github.com/chail233/gomory/releases/latest)下载 Linux 或 Windows 可执行文件，在配置文件所在目录启动。也可以在仓库根目录运行 `go run ./cmd/gomory`。

服务默认监听 `127.0.0.1:2333`。在另一个终端写入一段对话，再查询小林使用的技术。

```sh
curl --data-binary '小林使用 Go 编写服务。' http://127.0.0.1:2333/push
curl --json '[{"subject":"小林","relation":"使用"}]' http://127.0.0.1:2333/query
```

## 查询规则

`g.Query` 和 `POST /query` 都使用 JSON 数组。数组里的每个对象是一组条件，默认各取权重最高的 10 条记忆。

| 查询条件 | 含义 |
| --- | --- |
| `{"subject":"小林"}` | 以小林为主语的事实有哪些？ |
| `{"object":"Go"}` | 哪些事实指向 Go？ |
| `{"subject":"小林","relation":"使用"}` | 小林使用什么？ |
| `{"object":"Go","relation":"使用"}` | 谁使用 Go？ |
| `{"subject":"小林","object":"Go"}` | 从小林指向 Go 的关系有哪些？ |

实体名支持别名，关系须使用[关系词表](internal/memory/relations.go)中的原词。其他字段组合和未知关系会被跳过。

在[查询结果](docs/usage.md#查询结果)中，用 `memories` 里每条记忆的 `SourceMessageID` 匹配 `messages` 中的 `id`，即可找到对应的对话原文。

## 更多文档

- [配置参数](docs/usage.md#配置参数) · [导出离线图谱](docs/usage.md#导出离线图谱) · [数据库升级与恢复](docs/usage.md#数据库升级与恢复)
- [记忆写入、增强、衰减与自动遗忘](docs/memory.md)
- [开发与测试](docs/usage.md#开发与测试)
