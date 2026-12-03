# Cylism AI Go SDK

Cylism AI 业务应用 API 的 Go 客户端，要求 Go 1.24 或更高版本。使用标准库通过 HTTP 调用 `/api/ai/v1`。

## 安装与使用

```sh
go get github.com/SurryChen/cylism-ai-sdk-go@v0.2.0
```

在 Cylism AI 的「接入应用」中签发应用 API Key，并授权所需的 AI 能力或 Agent 版本。业务后端从环境或秘密存储读取 Key。

```go
import (
    "context"
    "os"
    "time"

    ai "github.com/SurryChen/cylism-ai-sdk-go"
)

func summarize(ctx context.Context, targetID, requestID, text string) (ai.Run, error) {
    client, err := ai.New(ai.Config{
        BaseURL: "https://ai.crazycoding.top",
        APIKey:  os.Getenv("CYLISM_AI_API_KEY"),
    })
    if err != nil {
        return ai.Run{}, err
    }

    ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
    defer cancel()
    return client.RunAndWait(ctx, requestID, ai.RunInput{
        Target: ai.Target{ID: targetID, Version: 1},
        Input:  map[string]string{"input": text},
    })
}
```

`Input` 根据目标的输入 Schema 填写。调用完成后检查 `Run.Status`。成功时读取 `Run.Result.Text` 或结构化输出，失败时读取 `Run.Error`，等待人工确认时返回 `waiting_approval` 快照。复用初始化后的客户端可共享 HTTP 连接池。

- `StartRun` 提交异步任务。重试同一次业务请求时复用幂等键和请求内容。SDK 将创建失败或结果不明的错误返回给调用方。
- 流式调用使用 `StartRun` 并设置 `Stream: true`，随后调用 `WatchRun`。处理 `output.delta` 可实时读取增量文本。订阅意外断开时按最后处理成功的序号补读，单次订阅最多重连三次。
- `GetRun`、`ListRuns`、`CancelRun` 分别查询详情、近期任务和请求取消。关闭订阅的 context 只结束本地等待。需要停止任务时调用 `CancelRun`。
- 通过 `errors.As` 读取 `*ai.APIError` 的 `StatusCode`、`Code`、`RequestID` 和 `RetryAfter`，区分限流、Token 额度用尽和费用超限。运行失败由快照表示。

生产环境使用 HTTPS。每个服务使用自己的应用 Key，额度、权限和用量由 Cylism AI 管理。

## 发布工具目录

部署服务时，使用 Cylism AI 管理员预配置的来源名称和发布密钥创建
`NewToolPublisher(ToolPublisherConfig{BaseURL: aiURL, Source: source, PublishKey: key})`，
然后调用 `publisher.SyncTools(ctx, tools)`。每项声明工具名、正整数版本、说明、
输入 Schema、可选输出 Schema、操作类型和超时秒数。相同版本和定义可重复同步，
修改定义时递增版本。新版本由管理员在工具管理中启用。

AI 使用该来源的独立调用凭据，向管理员配置的地址发送
`POST {"name":"tool_name","version":1,"arguments":{}}` 并读取 JSON 结果。
服务端按版本分派请求，并在权限范围内返回数据。发布密钥与调用凭据分别配置。
