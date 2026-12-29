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
                      └─ ./data:/app/data（TTS 缓存与长期记忆）
```

- 边缘只监听 `[::]:443`；容器内另开 `127.0.0.1:8080/nginx-health` 供 compose healthcheck。
- 后端 8000 仅在容器网络可达，宿主与其他站点不可直接访问。
- `persona-brain` 不再固定 `container_name`；单服务可用 `BRAIN_REPLICAS` / `deploy/scale.sh` 扩缩，nginx 通过 Docker DNS 返回的全部 A 记录轮询后端。
- 现有其他站点（workwork/chaoset/media/music/game）的网络、容器与配置不在本目录职责内，部署时不得改动。

## 服务器前置（已具备，勿重复创建）

- 目录：`/home/workuser/persona_ar/`（`deploy/` 与 `server/` 同级，compose 的 `build.context: ../server` 依赖该布局）。
- 网络：`docker network inspect ipvlan_docker` 存在，IPv6 段 `<SERVER_IPV6>/80`；本站固定 `<SERVER_IPV6>`（已占用：<SERVER_IPV6> workwork、<SERVER_IPV6> chaoset、<SERVER_IPV6> ops、<SERVER_IPV6> media、<SERVER_IPV6> music、<SERVER_IPV6> game）。
- 证书：`deploy/cert/cert.pem`、`deploy/cert/cert.key`（`*.chaoset.com` 通配源站证书，私钥 `chmod 600`）、`deploy/cert/cloudflare-origin-pull.pem`（CF Origin Pull CA）。证书与私钥只放在服务器，禁止提交仓库。
- 配置：`deploy/.env`（从 `.env.example` 复制）。`deploy/cert/`、`deploy/data/`、`deploy/.env` 均被 `.gitignore` 排除。

## 部署步骤

### 1. 同步代码到服务器

在仓库工作树根目录执行（`deploy/` 与 `server/` 同时同步，服务器需要源码构建）：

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

至少确认 `AR_DOMAIN=ar.chaoset.com`、`AR_IPV6=<SERVER_IPV6>`、`IMAGE_TAG`/`APP_VERSION`。真实 LLM/TTS key 只写服务器上的 `.env`，禁止入库。

`STORAGE_BACKEND` 默认 `file`，保持单实例文件存储。切到 `postgres` 前必须先停写、备份并完成文件数据导入，再在 `deploy/.env` 配置 `DATABASE_URL` 与和旧部署相同的 `AUTH_SECRET`；Postgres 模式的业务数据需单独配置数据库备份/PITR，`backup.sh` 只覆盖文件与 TTS 缓存。配置 `SHARED_STATE_BACKEND=redis`、`REDIS_URL` 和独立 `REDIS_KEY_PREFIX` 后，限流、LLM 日配额与 Space 房间/广播均可跨实例共享；扩副本仍需按验收清单验证，并同步 nginx 多上游。切换步骤见 [多实例共享存储与部署评估](../docs/architecture/multi-instance.md)。

### 4. 构建并启动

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

当前是「服务器从源码 build」阶段，镜像 tag 仅本地有效。回滚按以下顺序：

1. 升级前给旧镜像留底：`docker tag persona-brain:<旧tag> persona-brain:rollback && docker tag persona-ar-nginx:<旧tag> persona-ar-nginx:rollback`。
2. 代码回滚：`git -C /home/workuser/persona_ar checkout <上一个已验证提交>`（或重新同步旧版本 `deploy/` 与 `server/`），然后 `docker compose build && docker compose up -d`。
3. 保留旧镜像时应显式 `docker tag persona-brain:rollback persona-brain:<旧tag>`，把 `.env` 的 `IMAGE_TAG` 改回旧 tag 后 `docker compose up -d --no-build`。
4. 数据回滚：文件模式升级前 `tar -C deploy -czf persona-data-backup.tgz data`，回滚时先 `docker compose stop persona-brain` 再解包。Postgres 模式必须使用对应数据库备份/PITR 恢复，`deploy/data` 不再包含账号、订单与对话事实。
5. 回滚后重新跑上面的三条验证命令。

## 长期目标：服务器只 pull 不 build

当前为了尽快上线，由服务器拉源码并 `docker compose build`。这要求服务器具备构建网络（拉取 `golang:alpine` 与 Go modules），也让镜像缺少不可变版本。后续切换到：

- CI（GitHub Actions）构建并推送镜像到 GHCR：`ghcr.io/<org>/persona-ar-brain:<版本>`、`ghcr.io/<org>/persona-ar-nginx:<版本>`；镜像内通过 build arg 注入 `APP_VERSION`。
- 服务器 compose 删除 `build:`，`image:` 指向 GHCR 并固定版本/digest，部署改为 `docker compose pull && docker compose up -d`；服务器不再同步 `server/` 源码。
- 回滚即把版本号/digest 改回上一个已发布值，无需重新构建。

## 安全与运维

- 边缘是唯一公网入口：仅 IPv6:443 + CF mTLS；后端 8000 不 publish。
- 安全响应头（HSTS/nosniff/DENY/Referrer-Policy/Permissions-Policy）在 nginx 统一设置，后端 CORS 仍由 Go 服务处理。
- 日志轮转：json-file `max-size=10m`、`max-file=3`；资源上限：后端 512M/1 CPU，边缘 128M/0.5 CPU。
- 证书/私钥/token 只存在于服务器 `deploy/cert`、`deploy/.env` 与本机凭据目录；报告、commit、日志中不得出现其内容。
- `deploy/data/` 是后端持久化数据，清理容器前先备份；不要用 `docker compose down -v` 清理本站（本站未用命名卷，但保持习惯）。
