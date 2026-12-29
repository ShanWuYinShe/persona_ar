# PersonaAR 生产部署（ar.chaoset.com）

本目录是 PersonaAR 服务端（`server/`）的生产编排：Cloudflare 代理的边缘入口 + 自建 nginx 网关 + Go 情感大脑后端。
站点遵守独立子域约定：CF 只代理 `ar.chaoset.com`，源站仅暴露 IPv6，App/客户端 API 基址为 `https://ar.chaoset.com/api/v1`。

## 拓扑与链路

```
Cloudflare（AAAA ar.chaoset.com，proxied=true）
  └─ Authenticated Origin Pulls mTLS（zone: tls_client_auth=on）
       └─ <SERVER_IPV6>  [宿主 ipvlan_docker，external]
            └─ nginx :443（仅 IPv6，挂 cert/ 与 cloudflare-origin-pull.pem）
                 └─ persona-brain × N:8000（bridge 网络 edge，不 publish 端口）
                      ├─ ./data:/app/data（TTS 缓存与旧文件后端）
                      └─ data 内网 → postgres / redis（可选专用共享栈，不 publish 端口）
```

- 边缘只监听 `[::]:443`；容器内另开 `127.0.0.1:8080/nginx-health` 供 compose healthcheck。
- 后端 8000 仅在容器网络可达，宿主与其他站点不可直接访问。
- `persona-brain` 不再固定 `container_name`；单服务可用 `BRAIN_REPLICAS` / `deploy/scale.sh` 扩缩，nginx 通过 Docker DNS 返回的全部 A 记录轮询后端。
- `docker-compose.shared.yml` 提供本站独立的 Postgres/Redis；`COMPOSE_SHARED_DATA=1` 时由 `pull.sh`、`scale.sh`、`import-files.sh` 与 `backup-postgres.sh` 自动叠加，且只连接 internal 数据网络。
- 现有其他站点（workwork/chaoset/media/music/game）的网络、容器与配置不在本目录职责内，部署时不得改动。

## 服务器前置（已具备，勿重复创建）

- 目录：`/home/workuser/persona_ar/`（`deploy/` 与 `server/` 同级，compose 的 `build.context: ../server` 依赖该布局）。
- 网络：`docker network inspect ipvlan_docker` 存在，IPv6 段 `<SERVER_IPV6>/80`；本站固定 `<SERVER_IPV6>`（已占用：<SERVER_IPV6> workwork、<SERVER_IPV6> chaoset、<SERVER_IPV6> ops、<SERVER_IPV6> media、<SERVER_IPV6> music、<SERVER_IPV6> game）。
- 证书：`deploy/cert/cert.pem`、`deploy/cert/cert.key`（`*.chaoset.com` 通配源站证书，私钥 `chmod 600`）、`deploy/cert/cloudflare-origin-pull.pem`（CF Origin Pull CA）。证书与私钥只放在服务器，禁止提交仓库。
- 配置：`deploy/.env`（从 `.env.example` 复制）。`deploy/cert/`、`deploy/data/`、`deploy/.env` 均被 `.gitignore` 排除。

## 部署步骤

### 1. 同步部署文件到服务器

GHCR 拉取部署只需同步 `deploy/`，服务器无需 Go 构建环境：

```bash
COPYFILE_DISABLE=1 tar -C <仓库根> -cf - deploy | ssh workwork-server 'tar -C /home/workuser/persona_ar -xf -'
```

仅在使用源码构建回退时才需要同时同步 `server/`：

```bash
COPYFILE_DISABLE=1 tar -C <仓库根> -cf - deploy server | ssh workwork-server 'tar -C /home/workuser/persona_ar -xf -'
```

> macOS 的 tar 会把扩展属性写成 `._*` 元数据文件；`COPYFILE_DISABLE=1` 阻止该行为，避免服务器出现无意义垃圾文件。

### 2. 放置证书（本机 → 服务器）

```bash
ssh workwork-server 'mkdir -p /home/workuser/persona_ar/deploy/cert /home/workuser/persona_ar/deploy/data'
scp ~/work/dogod/cf_token_and_cert/chaoset.com/cert.pem workwork-server:/home/workuser/persona_ar/deploy/cert/cert.pem
scp ~/work/dogod/cf_token_and_cert/chaoset.com/cert.key workwork-server:/home/workuser/persona_ar/deploy/cert/cert.key
scp ~/work/dogod/cf_token_and_cert/cloudflare-origin-pull-ca.pem workwork-server:/home/workuser/persona_ar/deploy/cert/cloudflare-origin-pull.pem
ssh workwork-server 'chmod 600 /home/workuser/persona_ar/deploy/cert/cert.key'
```

### 3. 配置 .env

```bash
ssh workwork-server 'cd /home/workuser/persona_ar/deploy && cp .env.example .env'
```

至少确认 `AR_DOMAIN=ar.chaoset.com`、`AR_IPV6=<SERVER_IPV6>`、`PERSONA_BRAIN_IMAGE`、`PERSONA_AR_NGINX_IMAGE`、`IMAGE_TAG`/`APP_VERSION`。真实 LLM/TTS key 只写服务器上的 `.env`，禁止入库。

`STORAGE_BACKEND` 默认 `file`，保持单实例文件存储。准备多实例时优先使用仓库自带的独立 Postgres/Redis 叠加栈（`COMPOSE_SHARED_DATA=1`），不要复用 `hotspot` 等其他项目的数据库；也可以保持 `COMPOSE_SHARED_DATA=0` 并连接外部实例。切库前必须停写、备份并完成数据导入，具体步骤见 4.2 与 [多实例共享存储与部署评估](../docs/architecture/multi-instance.md)。

### 4. 拉取镜像并启动（推荐）

生产服务器从 GHCR 拉取 CI 已发布镜像，不执行源码构建：

```bash
ssh workwork-server 'cd /home/workuser/persona_ar/deploy && ./pull.sh <已发布的v*或sha-*tag> 1'
ssh workwork-server 'cd /home/workuser/persona_ar/deploy && docker compose ps'
```

`pull.sh` 会拉取 persona-brain/nginx 镜像（启用 `COMPOSE_SHARED_DATA=1` 时同时拉取 postgres/redis）、应用目标副本数、等待健康检查，并把 `IMAGE_TAG` / `BRAIN_REPLICAS` 写回 `deploy/.env`，后续直接执行 Compose 命令仍使用同一版本。首次发布若 GHCR 包仍为私有，需先在服务器执行只读 `docker login ghcr.io`。

离线回退时可继续从源码构建：

```bash
ssh workwork-server 'cd /home/workuser/persona_ar/deploy && docker compose build && docker compose up -d'
ssh workwork-server 'cd /home/workuser/persona_ar/deploy && docker compose ps'
```

新代码更新后必须带 `--build`（或先 `docker compose build`）；仅 `up -d` 不会重建镜像。

### 4.1 扩到多副本（Postgres + Redis 就绪后）

默认 `BRAIN_REPLICAS=1`。扩副本前必须已经完成文件数据导入、配置 `STORAGE_BACKEND=postgres`、`DATABASE_URL`、`AUTH_SECRET`、`SHARED_STATE_BACKEND=redis`、`REDIS_URL` 与 `REDIS_KEY_PREFIX`，并为 Postgres 配置独立备份/PITR。

先把目标副本数写入 `deploy/.env` 的 `BRAIN_REPLICAS`，再通过脚本扩缩：

```bash
cd /home/workuser/persona_ar/deploy
./scale.sh 2
```

`scale.sh` 会：

1. 以覆盖 entrypoint 的临时容器检查实际 Compose 环境，缺少 Postgres/Redis 配置时拒绝扩容，且不输出任何凭据。
2. 应用副本数并等待每个 `persona-brain` 容器变为 `healthy`。
3. reload nginx 清空旧 DNS 缓存，再通过容器内 `getent` 确认 `persona-brain` 至少解析出目标数量地址。

nginx 对变量 `proxy_pass` 的域名解析结果按 round-robin 使用；WebSocket 建连后固定在单个后端，若该实例故障客户端应重连，新连接会按当前 DNS 结果选择健康实例。回缩到单副本：

```bash
./scale.sh 1
```

不要给 `persona-brain` 重新设置固定 `container_name`，否则 Compose 无法创建第二个同名服务副本。

### 4.2 专用共享数据栈与文件导入

`docker-compose.shared.yml` 启动本站独立的 `postgres:18.4-alpine` 与 `redis:8.4-alpine`，数据写入 Compose 命名卷，端口不发布到宿主，只加入 `internal: true` 的 `data` 网络。先在 `deploy/.env` 准备独立凭据（不要复用其他项目密码，也不要把真实值写进仓库或日志）：

```dotenv
COMPOSE_SHARED_DATA=1
POSTGRES_DB=persona_ar
POSTGRES_USER=persona_ar
POSTGRES_PASSWORD=<独立随机值>
REDIS_PASSWORD=<独立随机值>
DATABASE_URL=postgres://persona_ar:<同一 Postgres 密码>@postgres:5432/persona_ar?sslmode=disable
REDIS_URL=redis://:<同一 Redis 密码>@redis:6379/0
REDIS_KEY_PREFIX=persona_ar:
```

`AUTH_SECRET` 必须保持切库前的值。外部数据库模式则保持 `COMPOSE_SHARED_DATA=0` 并只填写对应 URL；`backup-postgres.sh` 仅适用于上述专用 Postgres。

维护窗口内按顺序执行：

1. 预先拉取数据库镜像，随后停止 `persona-brain` 冻结写入；nginx 可暂时返回 502：

   ```bash
   docker compose -f docker-compose.yml -f docker-compose.shared.yml pull postgres redis
   docker compose stop persona-brain
   ./backup.sh
   ```

2. 对文件快照做 dry-run，再导入空库；`import-files.sh` 会再次确认应用已停止，`--apply` 只启动 Postgres，不提前启动应用：

   ```bash
   ./import-files.sh
   ./import-files.sh --apply
   ```

3. 确认导入报告中的账号数、余额合计、流水与订单一致后，把 `.env` 改为 `STORAGE_BACKEND=postgres`、`SHARED_STATE_BACKEND=redis`，再按当前镜像 tag 拉起完整栈：

   ```bash
   ./pull.sh <当前镜像tag> 1
   curl --noproxy '*' -sS https://ar.chaoset.com/healthz
   ```

   `/healthz` 应显示 `storage_backend=postgres`、`shared_state_backend=redis`。随后至少完成一次 [多实例验收清单](../docs/architecture/multi-instance.md)，再考虑 `./scale.sh 2`。

4. 立即做一次数据库备份，并配置定期任务：

   ```bash
   ./backup-postgres.sh
   # 例：每天 03:15 逻辑备份，保留天数由 KEEP_DAYS 控制
   # 15 3 * * * /home/workuser/persona_ar/deploy/backup-postgres.sh >> /home/workuser/persona_ar/deploy/backups.log 2>&1
   ```

   `backup-postgres.sh` 输出 `pg_dump --format=custom` 与 SHA256 校验文件。恢复前先停 `persona-brain`，再把 `.dump` 通过 `pg_restore` 导入专用 Postgres 并重新验收。命名卷属于业务事实数据，禁止执行 `docker compose down -v`。

### 5. DNS（Cloudflare，必须在服务器上调用：token 有 IP 白名单）

zone id：`dcb59c47a04d5ae1a35e014c867e2c65`。先查记录，不存在则创建、已存在则 PATCH 更新：

```bash
cat ~/work/dogod/cf_token_and_cert/cf_account_token | ssh workwork-server 'read TOKEN
curl -sS -H "Authorization: Bearer $TOKEN" \
  "https://api.cloudflare.com/client/v4/zones/dcb59c47a04d5ae1a35e014c867e2c65/dns_records?type=AAAA&name=ar.chaoset.com" '
```

创建记录（`proxied=true`，TTL=1=auto）：

```bash
cat ~/work/dogod/cf_token_and_cert/cf_account_token | ssh workwork-server 'read TOKEN
curl -sS -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  --data '{"type":"AAAA","name":"ar","content":"<SERVER_IPV6>","proxied":true,"ttl":1}' \
  "https://api.cloudflare.com/client/v4/zones/dcb59c47a04d5ae1a35e014c867e2c65/dns_records" '
```

已存在同名记录时用 `PATCH .../dns_records/<record_id>` 更新 `content` 与 `proxied`，不要新建重复记录。源站只登记 AAAA，禁止出现源站 IPv4。

## 验证

本机若配置了代理，必须加 `--noproxy '*'`，否则测到的是代理而非 CF 边缘：

```bash
curl --noproxy '*' -sS -i https://ar.chaoset.com/healthz
curl --noproxy '*' -sS -X POST https://ar.chaoset.com/api/v1/space/rooms \
  -H 'Content-Type: application/json' \
  -d '{"display_name":"部署验证","persona_id":"hoshino"}'
```

用创建响应里的 `room_id` 与 `self_id` 验证 WebSocket 握手（期望 `HTTP/1.1 101 Switching Protocols`；`--max-time` 只用于让 curl 自动退出）：

```bash
curl --noproxy '*' -i --http1.1 --max-time 5 \
  -H 'Connection: Upgrade' -H 'Upgrade: websocket' \
  -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: x3JJHMbDL1EzLkh9GBhXDw==' \
  'https://ar.chaoset.com/api/v1/space/ws?room_id=<room_id>&participant_id=<self_id>'
```

服务器侧容器状态：

```bash
ssh workwork-server 'cd /home/workuser/persona_ar/deploy && docker compose ps && docker ps --filter name=persona_ar --format "{{.Names}} {{.Status}}"'
```

补充核对：直连源站 IPv6 且不带 CF 客户端证书时，TLS 握手会被要求客户端证书并最终返回 400——这是 mTLS 生效的预期表现，不是故障。

## 回滚

源码 build 与 GHCR 拉取两种方式并存。GHCR 模式直接回滚到上一版本 tag；源码 build 模式按以下顺序留底镜像：

1. GHCR 模式：执行 `./pull.sh <上一个版本tag> <目标副本数>`；不可变 `sha-*` tag 也可用于精确回滚。
2. 源码 build 模式：升级前把当前两个镜像留底并标为 `:rollback`；仓库名取 `.env` 的 `PERSONA_BRAIN_IMAGE` / `PERSONA_AR_NGINX_IMAGE`，未设置时 Compose 默认使用 `ghcr.io/shanwuyinshe/persona-ar-brain` / `ghcr.io/shanwuyinshe/persona-ar-nginx`。
3. 源码 build 回滚：`git -C /home/workuser/persona_ar checkout <上一个已验证提交>`（或重新同步旧版本 `deploy/` 与 `server/`），然后 `docker compose build && docker compose up -d`；保留旧镜像时先用旧 tag 重新标记 `:rollback` 镜像，把 `.env` 的 `IMAGE_TAG` 改回旧 tag 后 `docker compose up -d --no-build`。
4. 数据回滚：文件模式升级前 `tar -C deploy -czf persona-data-backup.tgz data`，回滚时先 `docker compose stop persona-brain` 再解包。Postgres 模式先停写，再用 `backup-postgres.sh` 的最新 custom-format dump 执行 `pg_restore`（或按已配置的 PITR 恢复）；`deploy/data` 不再包含账号、订单与对话事实。
5. 回滚后重新跑上面的三条验证命令。

## GHCR 镜像发布与 pull 部署

`.github/workflows/container-images.yml` 在 PR 上只构建、不推送；`main` 与 `v*` tag 推送时构建并推送到 GHCR：

- `ghcr.io/shanwuyinshe/persona-ar-brain:<tag>`
- `ghcr.io/shanwuyinshe/persona-ar-nginx:<tag>`
- `main` 推送生成 `main`（移动标签）和 `sha-<12位提交>`（不可变）。
- release tag 生成同名版本标签和对应 `sha-*` 不可变标签。
- OCI source/revision label 将包关联到仓库；如果首次发布后包仍为私有，需在 GHCR Package settings 改为 public，或让服务器执行只读 `docker login ghcr.io`。

生产 Compose 默认解析到下面两个 GHCR 仓库；旧服务器 `.env` 即使没有 `PERSONA_BRAIN_IMAGE` / `PERSONA_AR_NGINX_IMAGE` 也会正确拉取 GHCR。需要自定义镜像仓库时可在 `.env` 覆盖：

```bash
cd /home/workuser/persona_ar/deploy
./pull.sh v2.4.0 2
```

`pull.sh` 先拉取 persona-brain/nginx（共享栈模式还会拉取 postgres/redis），再复用 `scale.sh` 的参数校验、副本健康等待、nginx reload 与 DNS 校验，成功后同步 `deploy/.env`。生产优先使用 `sha-*` 或已发布 `v*` tag，避免移动的 `main` 标签；服务器可以停止同步 `server/` 源码，只同步 `deploy/` 编排与证书配置。现有 `docker compose build` 路径保留作离线回退。

## 安全与运维

- 边缘是唯一公网入口：仅 IPv6:443 + CF mTLS；后端 8000 不 publish。
- 安全响应头（HSTS/nosniff/DENY/Referrer-Policy/Permissions-Policy）在 nginx 统一设置，后端 CORS 仍由 Go 服务处理。
- 日志轮转：json-file `max-size=10m`、`max-file=3`；资源上限：后端 512M/1 CPU，边缘 128M/0.5 CPU，Postgres 1G/1 CPU，Redis 256M/0.5 CPU。
- 证书/私钥/token 只存在于服务器 `deploy/cert`、`deploy/.env` 与本机凭据目录；报告、commit、日志中不得出现其内容。
- `deploy/data/` 是文件后端与 TTS 缓存；`postgres_data` 命名卷是 Postgres 业务事实，清理容器前分别用 `backup.sh` / `backup-postgres.sh` 备份，禁止用 `docker compose down -v`。
