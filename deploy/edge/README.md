# 网关与 Codex Runner 分机部署

目标是一个私有管理台、一个获授权的免费账号和一个可用模型。先确定两台主机各自的访问权限，Runner 所在环境须能直接使用官方服务。两边分别从同一提交构建根目录 Dockerfile 的 `gateway` 和 `runner` 目标，或导入对应镜像。每台主机用独立部署目录保存本机的 Compose 文件、配置和凭据。

## 网关

复制 [gateway.yaml](gateway.yaml) 和 [control.json](../control.json) 到同一目录。在该目录的 `.env` 指定 `NORA_GATEWAY_IMAGE`。首次部署生成凭据，升级时保留原值。

```sh
(umask 077
 set -eC
 admin=$(openssl rand -hex 32)
 master=$(openssl rand -hex 32)
 printf 'NORA_ADMIN_KEY=%s\nNORA_MASTER_KEY=%s\n' "$admin" "$master" > gateway.env)
docker compose -f gateway.yaml up -d
curl -f http://127.0.0.1:18081/healthz
```

备份时将主密钥和数据库分开存放。通过 SSH 转发访问管理台，使用服务器上的运维令牌。公网不要暴露 18081。

```sh
ssh -NT -L 127.0.0.1:18081:127.0.0.1:18081 user@gateway-host
```

将 [Nginx 示例](nginx.conf.example) 中的域名、证书路径及实例 ID 换成实际值。先用 HTTP 的 ACME 路径签发证书，再启用 HTTPS，检查 `nginx -t` 并配置续期后重载。若已有默认站点，沿用其监听配置。不要将其他路径回退到网关。验证公网上 `/admin/` 返回 404，未授权访问 `/v1/models` 返回 401。

## 可选的 HTTPS 控制台

默认保留上面的私有入口。需要在测试域名上登录时，使用支持会话专用请求头的网关镜像。将 [console.yaml](console.yaml) 放到 `gateway.yaml` 旁边，根据[账号说明](../../docs/control-plane.md#设置管理员账号)生成账号文件，将它放在该目录的 `console/admin.json`。文件只应包含邮箱与 Argon2id 哈希。使用镜像内网关进程的 UID，给文件设置只读权限。不要将凭据放进仓库或前端构建目录。

```sh
docker compose -f gateway.yaml -f console.yaml up -d gateway
curl -fsS http://127.0.0.1:18081/admin/api/auth
```

确认返回 `{"mode":"account"}`，再将 [console.inc](console.inc) 安装至 `/etc/nginx/snippets/nora-console.inc`，取消 HTTPS 虚拟主机内对应的 include 注释，执行 `nginx -t && systemctl reload nginx`。后续升级也要保留两份 Compose 文件。代理保留登录所需的源站信息，清除原始 Authorization，覆盖浏览器传入的会话头。只有有效登录会话能访问管理数据。服务器本机继续使用原运维令牌。

访问 HTTPS 根路径应跳转到 `/admin/`。检查登录、概览和退出，并确认无会话时 `/admin/api/status` 返回 401，`/healthz` 和未列出的内部路径返回 404。关闭公网控制台时先移除 include 并重载 Nginx，再按需恢复单文件 Compose。

## 独立 Runner

在另一台主机的部署目录放 [runner.yaml](runner.yaml)。在 `.env` 设置 `NORA_RUNNER_IMAGE` 和 `NORA_GATEWAY_ORIGIN=https://api-test.example.com`，后者不含 `/v1`。首次创建空的 `runner.env`，停机状态下由账号持有人在官方页面完成设备授权。不要共享验证码、挂载桌面配置或复制登录文件。

```sh
(umask 077; set -C; : > runner.env)
docker compose -f runner.yaml run --rm --no-deps --entrypoint codex runner \
  -c 'cli_auth_credentials_store="file"' login --device-auth
```

在该主机的 `runner.env` 填入 `NORA_ACCOUNT_EMAIL`、`NORA_WORKER_ID=codex-test-01`、`NORA_SEAT=codex-test` 和 `NORA_MODEL`。仅选择当前账号可用的真实模型 ID。此模板设置 `NORA_CODEX_PLAN=free`，每轮核对官方 CLI 返回的账号与套餐。预检要求限额快照可核实、未报告封锁且模型在 CLI 的清单中。预检不产生推理。

可在专用 Codex 订阅实例的 `runner.env` 中设置 `NORA_CODEX_REUSE=1`，排空后重建 Runner。删除该行或设为 `0` 并重建即可关闭。默认关闭。开启后同一进程会短暂保留临时线程并持有独占锁，手动登录或运行诊断前应排空并停止实例。详见[运行边界](../../docs/architecture.md#24luna-会话进程复用与缓存实验)。

开启复用后，每个 CLI 进程默认累计最多新建 8 个线程。可在 `runner.env` 中设置 `NORA_CODEX_MAX_THREADS=12` 等 1 至 16 的整数，排空并重建 Runner 后生效。空值、非整数或越界值会阻止服务启动。独立的 `-verify` 预检和关闭复用的实例忽略此项。删除该行并重建即可恢复默认值。

线程上限不改变席位并发数。达到上限或借用满 32 次后，现有会话仍可精确续接，需要新线程时先轮换进程，单进程最多借用 128 次。提高上限可能减少轮换，也会增加内存占用。用 `docker stats` 观察真实长上下文下的内存峰值，接近模板的 1536 MiB 限制时调低上限。

```sh
docker compose -f runner.yaml run --rm --no-deps runner -provider codex -verify
```

在管理台创建容量为 1 的席位，添加同 ID、席位和模型的 Codex 订阅反向 Runner。将独立的实例密钥作为 `NORA_WORKER_KEY` 写入该主机的 `runner.env`，权限 0600。执行 `docker compose -f runner.yaml up -d`，确认实例已连接且账号已核验。停止或更新时保留两个独立数据卷。

### 加州主机的独立登录容器

仅用于实际部署在美国加州的 Linux 主机。每个账号各用一个目录、一份 `.env` 和独立的 Compose 项目名。目录内同时放置 [runner.yaml](runner.yaml)、[runner.california.yaml](runner.california.yaml) 和 [california.timezone](california.timezone)。首次登录前准备空的 `runner.env`。采用此方式时以以下命令替代上面的通用登录步骤，后续始终用同一组项目名与配置文件。

```sh
california_compose() {
  docker compose -p nora-codex-second -f runner.yaml -f runner.california.yaml "$@"
}
california_compose --profile login run --rm --no-deps login
# Fill runner.env, verify the account and register the instance before startup.
california_compose run --rm --no-deps runner -provider codex -verify
california_compose up -d runner
```

登录服务仅挂载本项目状态卷和时区文件，不加载 `runner.env`。重新登录先排空、停止当前实例。检查镜像以非特权用户运行，宿主机具备对应时区文件，容器本地时间为 `America/Los_Angeles`，语言为 `en_US.UTF-8`。从同一容器网络核验实际出口、可用地址族和代理配置。环境变量不能改变公网出口，浏览器的网络和语言设置也独立于容器。登录码只在私密终端查看。第二台实例使用不同的实例 ID 和令牌，为该 ID 单独放行反向连接路径。

## 从客户端验收

为这个席位创建独立项目，签发短期平台 Key，只允许刚才的一个公开模型。将平台 Key 注入本机的 `NORA_CLIENT_KEY` 环境变量。使用[客户端说明](../README.md#用管理台接通-codex)先验证短文本和流式输出，再在仓库执行以下测试。它会消耗该账号额度，使用隔离的本机 CLI 目录，不使用服务器登录文件。

```sh
: "${NORA_MODEL:?set the registered public model}"
NORA_DEPLOYED_TEST=1 NORA_TEST_ORIGIN=https://api-test.example.com \
  NORA_MODEL="$NORA_MODEL" go test -count=1 -v -run '^TestDeployedCLI$' ./internal/codex
```

测试先核对授权模型列表，再让本机 Codex 读取临时目录的随机标记并检查最终回复。继续手动中止一条流，确认实例释放。用第二台设备和独立项目复测，吊销第一把 Key 后确认第二把仍可用。记录版本、计费路径和结论即可。
