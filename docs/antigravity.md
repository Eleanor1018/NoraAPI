# Antigravity 订阅 Runner

在独立实例里使用 Google 登录的 `agy`，通过 NoraAPI 的 `POST /v1/responses` 或 [Gemini generateContent](native-protocols.md) 收发文本。此处 Antigravity 是网关后端。若希望在本地用 Antigravity CLI 调用 Luna，请看[客户端配置](../deploy/README.md#原生协议接入-codex-runner)。

## 接入

本机验证环境为 macOS、`agy 1.6.4` 和专用 Google 测试账号。此适配器依赖该版本的配置、事件和用量格式。启动时检查版本，运行中请固定二进制，升级前先排空并重新跑离线验收。Windows 暂不支持这条路径。Linux 上请用独立容器或专用系统账号隔离文件和进程，尚未用真实订阅验收 Linux。

1. 在独立实例完成官方 `agy login`。使用单独的系统账号或隔离环境，避免读写桌面登录。`NORA_CLI_HOME` 指向这次登录所用的绝对 HOME 目录，权限为 `0700`。需使用官方 CLI 的文件登录方式，目录内的 `.gemini/antigravity-cli/antigravity-oauth-token-unified` 仅限本人读写。只有桌面钥匙串登录的实例不能直接接入。请勿导出或上传令牌。
2. 在该环境执行 `agy login --status` 和 `agy models`，核对 Google 账号和确切的 Gemini 模型 ID。管理台「添加后端」选择 Runner、Antigravity CLI 和订阅。为实例分配席位，填写同一模型 ID 和连接地址。使用[多模型配置](runner-models.md)时，逐个填写授权的 Gemini 模型 ID。`antigravity` 是保留厂商名，已有同名 API 直连需先改名。
3. 在 Runner 主机配置以下环境。分别通过私密配置注入预期登录邮箱 `NORA_ACCOUNT_EMAIL` 和专用 Runner 密钥 `NORA_WORKER_KEY`。不要同时配置 `GEMINI_API_KEY`、`GOOGLE_API_KEY` 或 `GOOGLE_APPLICATION_CREDENTIALS`。下面的端口和 ID 仅供本机示例使用。

```sh
go build -o bin/nora-runner ./cmd/runner
export NORA_CLI_HOME=/absolute/path/to/isolated/home
export NORA_WORKER_ID=agy-01 NORA_SEAT=seat-a
export NORA_AUTH_MODE=subscription NORA_MODEL=gemini-4-hydrogen-low
bin/nora-runner -provider antigravity -verify
bin/nora-runner -provider antigravity -listen 127.0.0.1:8090
```

在「账号与订阅」确认身份已核验、模型在清单内，再为该席位签发限制模型的客户端 Key。每轮在独占锁下核对登录。后台每两分钟空闲时刷新模型列表和 `agy usage --json`，仅识别 `gemini-weekly` 窗口。没有可信的额度读数时显示未知，已确认的额度阻断保留到明确恢复。账号邮箱、登录文件和原始 CLI 输出不会传给网关。

## 请求与隔离

接收纯文本和完整消息历史，可流式返回。拒绝工具、图片和单独的 `reasoning.effort`。启动参数选择 CLI 的模型档位。每次新建隔离会话时，Runner 创建新的 HOME 和空工作目录，只链接专用登录文件。使用自定义纯文本 agent、权限限制和调用前钩子。即使工具被拒后 CLI 返回 `SUCCESS`，发现工具步骤或空响应仍终止本轮。临时目录含 CLI 自身的会话记录，正常回收时删除。请仅用于本人或单独授权的可信实例，勿把 CLI 工具策略作为多租户的系统沙箱。

默认每轮启动新进程。试用复用时，在启动 Runner 前设置 `NORA_AGY_REUSE=1`。请求带稳定的 `Thread-Id`，每次携带完整历史，包括上次原样返回的助手文本和末尾换行。作用域、历史、指令或模型变化会启动新进程。每个实例同时只保留一个会话，空闲 90 秒、累计 16 轮、账号探测、取消或错误均触发回收。删除开关并重启可恢复逐轮隔离。

## 本机对照实验

2026-12-28 使用 `gemini-4-hydrogen-low`，真实 Google Starter 测试额度。独立的本机网关通过 HTTP 连接一个 Runner。每组创建一次性客户端、管理和 Runner 密钥，退出即失效。用合成文本生成带随机标记的 480 行和 1,600 行前缀，要求模型只回复 `OK`。首轮后续问，换会话时重放第二轮的完整请求，仅换会话标识。分组之间不复用前缀。网关与客户端的首字均以第一个非空文本增量计，客户端总耗时到 SSE 流结束，单位毫秒。

| 逐轮重建 | 缓存 / 输入 token | 网关首字 | 客户端首字 | 客户端总耗时 |
| --- | ---: | ---: | ---: | ---: |
| 480 行首轮 | 0 / 5,774 | 6,354 | 6,356 | 7,025 |
| 同会话第二轮 | 0 / 5,795 | 6,866 | 6,867 | 7,546 |
| 换会话重放 | 0 / 5,795 | 7,043 | 7,045 | 7,743 |
| 1,600 行首轮 | 0 / 18,094 | 6,302 | 6,303 | 6,947 |
| 换会话重放 | 0 / 18,115 | 7,150 | 7,151 | 7,805 |
| 同会话第二轮 | 0 / 18,115 | 7,425 | 7,426 | 8,148 |

| 开启复用 | 缓存 / 输入 token | 网关首字 | 客户端首字 | 客户端总耗时 |
| --- | ---: | ---: | ---: | ---: |
| 1,600 行首轮 | 0 / 18,096 | 8,995 | 8,997 | 9,099 |
| 同会话第二轮 | 16,039 / 18,235 | 17,712 | 17,713 | 17,841 |
| 同会话第三轮 | 16,186 / 18,363 | 12,199 | 12,201 | 12,277 |
| 换会话重放 | 0 / 18,117 | 7,382 | 7,384 | 7,460 |
| 480 行首轮 | 0 / 5,776 | 7,602 | 7,605 | 7,680 |
| 同会话第二轮 | 3,719 / 5,918 | 5,203 | 5,204 | 5,281 |
| 同会话第三轮 | 3,869 / 6,063 | 4,614 | 4,616 | 4,775 |
| 换会话重放 | 0 / 5,797 | 7,527 | 7,529 | 7,579 |

- **命中率**按缓存读取量之和除以可计算的输入量之和。基线 0 / 71,688。开启后全部 8 次为 39,813 / 96,365（41.31%），只计 4 次续聊为 39,813 / 48,579（81.96%）。短前缀续聊 63.33%，长前缀续聊 88.05%。首轮与换会话重放均为 0。
- **延迟**按管理台的最近秩算法合并原始样本。基线网关首字 P50 / P95 为 6,866 / 7,425 毫秒。复用组为 7,527 / 17,712 毫秒。所有请求排队耗时为 0，客户端与网关首字差不超过 3 毫秒。两组轮次数和执行时间不同，样本很少，P95 即各组最大值。实验支持同会话可复用缓存，未证明首字稳定变快。未定位长前缀两次慢响应的具体原因。
- **验收范围**包括 14 次完成的真实网关调用、原样回复、终态、用量、会话亲和和排空后拒绝派发（503）。调试阶段另有一次收到答案后 CLI 清理超过 2 秒而判失败，已单独把该适配器的退出宽限调整为 10 秒并补回归测试。表中只计修复后的完整组，不含直接 CLI 调试。
- **计数校准**使用真 CLI 和本机模拟上游，输入 20、缓存 12、输出 3 时，`agy` 返回输入 8、缓存 12、总量 11。每个 `result.usage` 是会话累计值。先逐字段取增量，再将缓存读取加回输入和总量，避免把同一缓存多算或出现超过 100% 的命中率。字段缺失或回退时不推测缓存命中。输出包含思考 token，本实验不以短回复估算可见文字的生成速度。

### 离线验证

macOS 上使用已安装的 `agy 1.6.4`，临时模拟身份、回环上游和系统网络限制。无需真实 Google 账号。

```sh
NORA_ANTIGRAVITY_OFFLINE_CLI="$(command -v agy)" \
  go test -race -count=1 -run 'TestAgy|TestAntigravity' ./internal/textcli
```

### Linux 可行性

已在 macOS arm64 离线交叉编译 Linux amd64、arm64 的 Runner 和 `internal/textcli` 测试程序。两种架构均得到静态 ELF。此结果只覆盖 Go 程序。Linux 版 `agy` 的可用性、真实登录、凭据续期、工具拦截和用量仍需目标环境逐项验证。

在已有依赖缓存的 Linux 隔离环境，可先运行不需要官方 CLI 或登录的测试。

```sh
GOPROXY=off go test -count=1 -run 'TestAgySharedSubscriptionLifecycle|TestAntigravity(Profile|Probe|Quota)$' ./internal/textcli
```

Linux 路径通过进程组清理子进程，不具备 macOS 的 `sandbox-exec` 规则。需要独立非特权运行环境、专用可写 HOME、允许创建符号链接的临时目录和 `/bin/sh`。真实验收前先核对目标架构上的官方 CLI 版本、文件登录方式与目录权限。在隔离环境内逐项检查登录状态、授权模型和额度，再通过 `-verify`。核验阶段不发推理请求。
