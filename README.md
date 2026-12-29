# 次元回响 (Persona AR)

[![Powered by DeepSeek Harness](https://img.shields.io/badge/powered_by-dsh-4D6BFE.svg)](https://github.com/deepseek-ai/deepseek-harness)

**Persona AR** 是一款基于增强现实 (AR) 与专属拟人情感大模型的 Android 应用程序。借助手机摄像头将二次元纸片人“星野”投射在现实世界中（桌面、地面、床头等），并结合专属情感后端服务，实现如同真实人类般富有情绪波动、好感度羁绊与身体触碰反馈的深度陪伴交流。

---

## 🌟 核心特性

### 1. 纯 3D 物理空间定位与现实光影融合
- **真 3D 手办空间引擎 (Filament + 全动作骨骼 + 6DoF 视觉惯性追踪)**：
  - 离线 Filament PBR 渲染 VRM 手办：世界坐标系方向光真实投射 PCSS 柔和接触阴影、6 方向环境光实时更新 2-Band IBL 球谐与环境反射立方体贴图、相机同轴柔光补光与按环境照度自动 EV100 曝光。
  - **视觉-惯性 6DoF 360° 空间定位**：零 GMS 依赖的 `UniversalSensorSurfaceTracker` 融合 `GAME_ROTATION_VECTOR` 重力校平与关键帧锁定 2 点 RANSAC 稀疏光流追踪，静止持握零漂移、拿着手机绕模型走动 360° 可稳定观察正面、侧面与背面。
  - **华为 AR Engine 官方 SLAM（华为设备）**：设备端安装并启用华为 AR Engine 服务时，自动改用官方的 6DoF 位姿、水平平面与 `hitTest` 空间锚定，相机画面由 AR Engine 直接输出（App 固定竖屏，相机 UV 水平翻转），非华为设备保持零 GMS 的自研路径。
  - **桌面平面地标 6DoF 可复现定位**：锚定后把关键帧稀疏光流特征反投影到桌面平面形成固定 3D 地标，之后每帧用「已知 IMU 旋转 + 地标屏幕观测」线性解算相机三维位置；相机位置不再依赖帧间尺度递推累计，因此手机沿同一轨迹往返会回到同一视角，拖拽模型后也不会漂回。纯数学由 `PlanarPoseSolver` 与 JVM 回归测试覆盖（圆弧去返后相机位置、模型投影均回到起点）。
  - **出画精确方位箭头**：模型离开视野时，屏幕边缘箭头按相机**视空间**实时方位/仰角指向模型（画面中心为 0°，倾斜手机时不会把上方误报成下方），显示「右前方 37.4°」、距离与一位小数仰角（略高/略低于视线）；目标点取模型视觉中心（脚底上方 11cm），距离仍按脚底锚点。
  - **射线-桌面求交精准拖拽**：单指拖拽严格沿着物理桌面水平面射线求交重定位，指哪拖到哪，松手稳停、零回弹。
  - **全身骨骼动作与平滑混合**：支持挥手、点头、摇头、鞠躬、跳跃、噘嘴、害羞捂脸、打哈欠、打瞌睡、得意叉腰、桌沿垂腿坐，以及基于 3D 骨骼屏幕投影精确拾取的摸头/戳脸/牵手/拥抱触摸反应；全关节四元数 Slerp 交叉淡入消除动作切帧突变。
  - **VRM 表情 + 真实口型**：41 个 blend shape 平滑驱动微笑/害羞/生气/惊讶/困倦与随机双连眨眼，`Visualizer` 采样真实语音振幅驱动嘴型开合。

### 2. 模拟真实人类的情感交互大脑
- **多维度情绪与动作驱动**：
  - 情感状态机包含 7 种情绪：`JOY`（喜悦）、`SHY`（害羞）、`SAD`（委屈）、`SURPRISED`（惊讶）、`THINKING`（思考）、`ANGRY`（傲娇生气）、`NEUTRAL`（平静）。
  - 自动触发肢体动作：`WAVE`（挥手）、`BLUSH`（害羞捂脸）、`NOD`（点头）、`POUT`（噘嘴）、`JUMP`（开心轻跳）。
- **身体部位触碰交互 (Touch Reaction)**：
  - 支持直接点击角色身体部位，配合物理震动反馈：
    - **摸头 (HEAD)**：害羞闭眼享受，好感度大幅上升。
    - **戳脸 (CHEEK)**：嘟嘴傲娇反抗，吐槽“纸片人被捏也是会痛的哼”。
    - **牵手 (HAND)**：光子共振，脸红心跳。
    - **拥抱 (BODY)**：深层情感羁绊反馈。
- **好感度与羁绊成长系统 (Affinity System)**：
  - 随着日常对话与陪伴，好感度逐步进阶：**初识 (Curious) → 熟络 (Friendly) → 信赖 (Trusting) → 依恋 (Deeply Attached)**。
  - 语气、态度与反应随好感度显著变化，真正模拟真实恋爱/养成陪伴感。

### 3. 拟人语音与实时口型同步 (Lip-sync)
- **真人级神经网络语音**：后端默认使用微软 Edge 神经网络 TTS（免费无需 key，四角色分别对应女声 `zh-CN-XiaoyiNeural` / `zh-CN-XiaoxiaoNeural` / `zh-TW-HsiaoYuNeural` / `zh-TW-HsiaoChenNeural`），并按 9 种情绪与羁绊等级实时调整语速/音高/音量（喜悦轻快、害羞软糯、困倦放慢…），合成前自动清洗 emoji/舞台说明与 XML 特殊字符；磁盘 SHA256 缓存命中后毫秒级返回。
- **真实口型开合**：Android `Visualizer` 采集播放中的真实音频波形 RMS 驱动 3D 手办 VRM 口型 morph 与头部微动；失败时自动回退端侧 TTS。
- **全双工连麦与实时打断**：支持长按麦克风对讲与连续连麦，内置 320ms 预卷环形音频缓冲（`VoiceAudioBuffer`）与服务端轮次取消栅栏，开口瞬间毫秒级中断前轮播报与上游推理。

### 4. 共享物理空间与附近替身
- **同处一室**：创建或输入 6 位空间码进入同一共享空间；房主与其他成员在桌面上依次轻触同一对物理参照点（相距 ≥15cm）完成两点评分校准，服务端据此解算每台设备的「本地 AR 世界 → 房间坐标」相似变换。
- **发现附近的人**：校准后，附近成员以真实 3D GLB 替身出现在其真实方位，与本机手办共享同一个 Filament 场景/相机/灯光/IBL，拥有独立骨骼与低频待机/动作；名牌显示实时距离与 8 扇区方位，成员位姿约 2.4Hz 同步并随走动实时更新。
- **与替身互动**：轻触附近替身名牌可挥手、比心或打招呼，服务端把互动事件转发给目标用户；目标端会看到替身的动作反馈与浮空提示。
- **3D 替身性能边界**：同一 Filament 场景内最多加载 2 个远端替身（`MAX_REMOTE_FIGURES`），共享唯一 Renderer/SwapChain。所有远端共用一份基础 GLB（`RemoteFigureGroup` 用 gltfio instanced asset 创建 2 个实例），按 persona 只覆盖发色/瞳色/服装等 5 张 256px 关键贴图与 `baseColorFactor`；本机手办仍使用自己的资产。远端骨骼空闲 10Hz、动作 15Hz 更新，关闭表情 morph 与阴影投射，离开视野即缩到 0 参与剔除，离开房间释放共享资产。更多替身或更高画质需要远端专用低模/无纹理 LOD，不能直接叠加完整 GLB。

---

## 🏗️ 项目架构

```
persona_ar/
├── android/                     # Android AR 客户端
│   ├── app/src/main/
│   │   ├── java/com/persona/ar/
│   │   │   ├── ar/             # 6DoF 追踪（自研 / ARCore / 华为 AR Engine）、CameraX 内参与光学探针
│   │   │   ├── audio/          # 音频播放、TTS 兜底与口型振幅采样、麦克风拾音
│   │   │   ├── character/      # 纯 3D Filament 渲染管线、骨骼动画、VRM 表情与漫画 VFX
│   │   │   ├── data/           # 数据模型、Retrofit API Client、Repository
│   │   │   │   └── space/      # 共享空间模型、房间坐标相似变换、附近成员数据
│   │   │   ├── ui/             # Jetpack Compose UI、MVI ViewModel、状态管理
│   │   │   │   └── components/ # 聊天气泡、对讲输入栏、好感度胶囊、设置、共享空间面板、方位箭头、附近替身
│   │   │   ├── MainActivity.kt
│   │   │   └── PersonaApplication.kt
│   │   └── AndroidManifest.xml
│   ├── build.gradle.kts
│   └── settings.gradle.kts
├── server/                      # 专属情感后端服务 (Go + Gin + Gorilla WebSocket)
│   ├── cmd/server/             # 服务入口
│   ├── internal/
│   │   ├── api/                # 对话/语音/触碰/记忆/商城/ASR/WS 全双工路由
│   │   ├── persona/            # 角色人设、情绪动作状态机、长期记忆
│   │   ├── space/              # 共享空间房间、两点评分校准、成员位姿与互动广播（协议见 protocol.md）
│   │   ├── llm/                # OpenAI 兼容大模型接入与内置拟人规则降级
│   │   ├── asr/                # Whisper 兼容语音识别与内置降级
│   │   └── tts/                # 微软 Edge 神经网络语音 + 情绪韵律 + 版本化缓存
│   ├── internal/test/          # Go 单元测试
│   ├── Dockerfile
│   └── go.mod
├── docker-compose.yml           # 一键容器化部署
└── README.md
```

---

## 🚀 快速启动指南

### 1. 启动专属情感后端服务

#### 方式 A：Docker 一键拉起（推荐）
```bash
docker compose up -d
```

#### 方式 B：本地 Go 运行
```bash
cd server
go run ./cmd/server
```
服务将在 `http://0.0.0.0:8000` 启动，健康检查端点为 `http://localhost:8000/healthz`。

> **提示**：服务内置了高拟真二次元情感大脑与离线规则库，即使不配置外部 API Key 也能开箱畅快体验！如需接入真实外部大语言模型，只需在 `.env` 或环境变量中传入 `LLM_API_KEY`（`docker-compose.yml` 通过 `${VAR:-default}` 透传，无需改文件），同时挂载 `./server/data:/app/data` 持久化好感度、回忆手账与语音缓存；ASR 相关变量同样支持 `ASR_PROVIDER` / `ASR_API_KEY` / `ASR_LANGUAGE` 等配置。
>
> **语音**：默认使用微软 Edge 神经网络 TTS（`TTS_PROVIDER=edge`，免费无需 key，需服务端可访问 `speech.platform.bing.com`；受限网络可设 `TTS_PROXY`）。也可用 `TTS_PROVIDER=openai` + `TTS_BASE_URL/TTS_API_KEY/TTS_MODEL/TTS_OPENAI_VOICE` 接入任意 OpenAI 兼容 `/audio/speech` 服务。合成失败时客户端自动回退端侧 TTS。
>
> **账号与计费**：服务端大模型仅对登录且有余额的账号开放，按 token 扣费并写流水（默认注册赠送 ¥1 体验金）；余额不足时客户端需充值或在设置中配置自己的大模型（App 内直连，不经过服务端）。管理员充值需配置 `ADMIN_TOKEN`，登录态签名密钥用 `AUTH_SECRET` 固定，价格与赠送额可用 `LLM_PRICE_INPUT_FEN_PER_1K` / `LLM_PRICE_OUTPUT_FEN_PER_1K` / `SIGNUP_BONUS_FEN` 调整。

#### 生产部署要点

- **支付渠道（可选）**：内置微信 H5、支付宝手机网站与 Mock 三类充值渠道，未配置密钥的渠道自动禁用。微信需商户号/AppID、API 证书序列号与私钥、APIv3 密钥、微信支付平台公钥，并配置 `WECHAT_PAY_*` 与 `NOTIFY_URL`（H5 支付还需在商户平台报备域名）；支付宝需应用签约手机网站支付，配置 `ALIPAY_APP_ID`/`ALIPAY_NOTIFY_URL` 并把应用私钥与支付宝公钥放到 `deploy/secrets/`（容器只读挂载）。回调地址固定为 `https://<域名>/api/v1/pay/notify/wechat` 与 `/api/v1/pay/notify/alipay`。`PAY_MOCK_ENABLED` 仅本地联调，生产必须保持 false；退款与对账尚未实现。
- **退款与对账（可选）**：管理员可在 `/admin` 对已支付订单整单/部分退款（微信/支付宝/Mock），退款前校验账号余额，成功后写 `payment_refund` 流水；后台「对账」面板按日期比对订单与流水，可发现差异。退款回调地址：`/api/v1/pay/notify/wechat/refund` 与支付宝统一通知；新增可选 `WECHAT_PAY_REFUND_NOTIFY_URL`、`ALIPAY_REFUND_NOTIFY_URL`。渠道账单文件与主动查单尚未接入。
- **会员月卡（可选）**：用户在 App 设置页用余额开通/续费 `vip30` 月卡（默认 1000 分/30 天），外部 LLM 调用按 `VIP_DISCOUNT_PERCENT`（默认 50）计费；购买写 `membership_purchase` 流水，后台可赠送会员。配置 `VIP_MONTH_PRICE_FEN`、`VIP_DISCOUNT_PERCENT`；暂不支持自动续费。
- **数据导出与注销（合规）**：客户端设置页「导出我的数据」复制 JSON 到剪贴板（`GET /api/v1/auth/export`），包含账号资料、会员、签到、账单流水、长期记忆（`memories`）与各角色聊天状态（`chat_states`，含历史消息/好感度/心情）；「注销账号」需密码确认（`DELETE /api/v1/auth/account`），仍有余额或有效会员时默认 409（`requires_forfeit_confirmation`），客户端复选框确认后带 `confirm_forfeit: true` 即可注销并放弃剩余权益；成功后删除长期记忆与聊天状态，旧 token 立即失效，流水去标识化保留。

- **对话数据账号隔离**：`/chat/interact`、`/voice/interact`、`/vision/interact`、`/persona/touch`、`/persona/status`、`/persona/switch`、`/persona/reset`、`/persona/memories*` 与 `/ws/continuous` 必须登录，聊天历史、好感度、长期记忆等一律归属登录账号 id（忽略请求里的 `user_id`），未登录返回 401，避免旧版「user_default」被所有账号共享。- **多管理员与审计（可选）**：`ADMIN_TOKENS=name:token,name2:token2` 配置具名管理员（`ADMIN_TOKEN` 仍为 `admin`）；充值/设余额/兑换码/封禁/退款/赠送会员写入 `data/billing/admin_audit.jsonl`，后台「操作审计」可查（`GET /api/v1/admin/audit`、`GET /api/v1/admin/me`）。审计不含令牌、密码与兑换码明文。
- **监控与备份**：`GET /metrics` 输出 Prometheus 文本指标（HTTP 请求计数/耗时、用户数、余额合计、充值合计、会员数、已付订单、运行时长、版本），不含凭据；`deploy/backup.sh` 打包 `deploy/data` 到 `deploy/backups` 并按 `KEEP_DAYS`（默认 14）天轮转，可加 cron：`0 3 * * * /home/workuser/persona_ar/deploy/backup.sh >> /home/workuser/persona_ar/deploy/backups.log 2>&1`。
- **存储后端与多实例限制**：默认 `STORAGE_BACKEND=file`、`SHARED_STATE_BACKEND=memory`，此时仍只支持单个 `persona-brain`。显式切到 `postgres` 并配置 `DATABASE_URL`、相同的 `AUTH_SECRET` 后，账号、账务、订单、记忆与对话状态进入共享数据库；现有文件数据可通过运行镜像内置的 `persona-import` 校验导入。再配置 `SHARED_STATE_BACKEND=redis`、`REDIS_URL` 与独立 `REDIS_KEY_PREFIX` 后，限流、LLM 两级日配额与 Space 房间/广播都可在实例间共享。仓库提供仅内网可达的 `deploy/docker-compose.shared.yml` 独立 Postgres/Redis 叠加栈，以及 `import-files.sh` / `backup-postgres.sh` 迁移备份脚本。生产扩缩使用 `deploy/scale.sh 2`（或 `1`）：脚本会拒绝非 Postgres+Redis 配置、等待全部副本 healthy，并 reload nginx 验证多地址 DNS。CI 会把 server/nginx 镜像推送到 GHCR（`main` 与 `v*` tag），服务器可用 `deploy/pull.sh <tag> <副本数>` 按不可变镜像部署；扩副本前仍需完成双实例验收与数据库备份配置。目标架构与迁移步骤见 [docs/architecture/multi-instance.md](docs/architecture/multi-instance.md)。
- **运营与增长（可选）**：`GET /admin` 提供内嵌管理后台（浏览器输入 `ADMIN_TOKEN`，可查用户/充值/设余额/封禁/兑换码/流水与收入统计）。每日签到与邀请返利金额可用 `CHECKIN_BONUS_FEN`、`INVITE_BONUS_FEN`、`INVITE_WELCOME_FEN` 调整；登录 token 带版本号，改密/登出会吊销旧 token。
- **健康检查与版本核对**：`GET /healthz` 返回 `status` / `service` / `version` / `build_commit` / `go_version` / `uptime_seconds` / `llm_mode` / `tts_provider` / `asr_provider` / `storage_backend` / `shared_state_backend`；部署后用 `build_commit` 核对线上跑的提交（镜像构建时由 `APP_COMMIT` 注入，`APP_VERSION` 注入版本），`uptime_seconds` 用来看进程是否刚重启。
- **请求体上限**：`/api/v1` 下 JSON 请求上限默认 8 MiB（`MAX_REQUEST_BYTES`）、ASR 音频上传（`/api/v1/asr/transcribe`）上限 32 MiB（`server/internal/api/body_limit.go`），超限直接回 413。
- **IP 限流**：`/api/v1` 按客户端 IP 令牌桶限流，默认 20 req/s、突发 40，可用 `RATE_LIMIT_RPS` / `RATE_LIMIT_BURST` 调整；超额返回 429 `{"error":"rate_limited","retry_after_ms":N}` 并带 `Retry-After` 头。`/healthz` 与 WebSocket 升级请求不限流。
  - **可信代理** `RATE_LIMIT_TRUSTED_PROXIES`（默认 `127.0.0.1,::1`，逗号分隔）：同机 nginx 反代保持默认；直连无反代设 `none`；Cloudflare 等外部反代填其回源 IP 段，否则 `X-Forwarded-For` 可被伪造绕过限流，或所有用户共用回环 IP 一个桶被 429。
  - `SHARED_STATE_BACKEND=memory` 时令牌桶按进程独立计数，限额约为单机值 × 实例数；配置 `redis` 并使用相同 `REDIS_KEY_PREFIX` 后由 Redis Lua 共享计数。
- 环境变量模板见仓库根目录 `.env.example`（复制为 `.env` 后按需填写，密钥留空则回退内置规则/端侧能力）。

### 2. 下载预编译 APK（推荐）

项目的 [GitHub Releases](../../releases) 提供每个正式版本（`v*` tag）的 Release APK：
下载 `persona-ar-vX.Y.Z.apk` 直接安装即可（签名方式与升级注意事项见下文「发布签名与版本升级」）。

#### 发布签名与版本升级

- **签名方式**：Release APK 的签名由仓库 Secrets 决定——配置 `ANDROID_KEYSTORE_BASE64`（base64 编码的 jks）、`ANDROID_KEYSTORE_PASSWORD`、`ANDROID_KEY_ALIAS`、`ANDROID_KEY_PASSWORD` 四项后使用固定签名密钥；可选 `ANDROID_CERT_SHA256` 作为指纹门禁（与实际证书不一致时发布流程直接失败）。
- **未配置时**：回退 AGP 自动生成的 debug keystore，**每次发布签名都不同**，用户覆盖安装会报 `INSTALL_FAILED_UPDATE_INCOMPATIBLE`，只能卸载重装（App 数据会清空）。
- **配置方法**（在仓库有 admin 权限时执行，密钥不会进入仓库）：
  ```bash
  gh secret set ANDROID_KEYSTORE_BASE64 --repo <owner>/<repo> < release.jks.b64
  printf '%s' "<storePassword>" | gh secret set ANDROID_KEYSTORE_PASSWORD --repo <owner>/<repo>
  printf '%s' "<keyAlias>"      | gh secret set ANDROID_KEY_ALIAS       --repo <owner>/<repo>
  printf '%s' "<keyPassword>"   | gh secret set ANDROID_KEY_PASSWORD    --repo <owner>/<repo>
  printf '%s' "<certSha256>"    | gh secret set ANDROID_CERT_SHA256     --repo <owner>/<repo>
  ```
  证书指纹可用 `keytool -list -v -keystore release.jks -alias <alias> | grep SHA256` 获取（去掉冒号、转小写）。
- **升级提示**：当前版本使用与旧版不同的签名；若从更早版本升级，请先卸载旧版再安装（数据会清空）。同签名版本之间可直接覆盖升级，好感度/记忆/设置保留。
- **发布说明**：若仓库存在 `docs/release-notes/<tag>.md`，发版流程用其内容作为 Release 正文；否则回退自动生成发布说明。

### 3. 本地构建与运行 Android 客户端

1. 打开 Android Studio，选择 **Open** 并导入 `android` 目录。
2. 选择运行设备（**真机优先**）：
   - 先枚举设备：`adb devices -l` 中只有状态为 `device` 的设备可用；选中后所有命令固定加 `-s <serial>`。完整设备判定流程见用户级 skill `android-emulator-debug`。
   - 本项目 **ARCore 是可选能力**：`AndroidManifest.xml` 中 `android.hardware.camera.ar` 声明 `required="false"`、`com.google.ar.core` 元数据为 `optional`，依赖 `com.google.ar:core`（版本见 `android/app/build.gradle.kts`）。设备有可用 ARCore 时走物理平面检测与空间锚定，否则自动使用基于 IMU 与稀疏光流的通用 6DoF 空间追踪器，纯 3D 手办与环绕观察照常运行。
   - 空间追踪按 **ARCore → 华为 AR Engine → 自研 `UniversalSensorSurfaceTracker`** 的顺序选择：华为设备且设备端 AR Engine 服务可用时走官方 SLAM（logcat 打印 `HuaweiAREngine: route huawei=true`），依赖 `com.huawei.hms:arenginesdk`（版本见 `android/app/build.gradle.kts`，需与设备端 AR Engine 服务版本匹配）。
   - **华为 AR Engine 的平面/锚定验收**：点击地面/桌面应命中水平向上平面（logcat `anchor created ... distance=`），无水平平面时不会把模型锚到墙面；拖拽沿桌面平面重定位；松手先保留视觉落点、下一帧用 hitTest 命中水平平面创建锚点（无平面时停在落点、不回弹，本机 AR Engine 3.0.0.11 的 createAnchor 会抛 ARResourceExhaustedException）。华为路径不依赖 GMS，可在无 GMS 的华为真机上完整验收。
   - 因此 **ARCore 物理平面 / 空间锚定必须在支持 ARCore 的真机上验收**：`adb -s <serial> shell pm list features | grep android.hardware.camera.ar` 有输出，且设备可用 Google Play AR 服务（应用内由 `ArCoreApk.checkAvailability()` 判定，降级时 logcat 会打印 `ARSessionManager` 的 Universal Sensor 日志）。其余部分（Filament 3D 渲染与光影融合、动作表情、6DoF 视觉惯性追踪与拖拽、语音交互）普通真机满足 API 26+ 与 ABI 匹配即可验证；无 ARCore 的真机只能验证这些降级路径。
   - 没有符合条件的真机时才用模拟器（推荐 API 26+），并记录原因；模拟器只能验证非 AR 部分，虚拟相机与模拟传感器画面不能替代真机 AR 透视与空间追踪结论。
3. 运行构建：
   - 如果使用 Android 模拟器，App 默认自动连接宿主机 `http://10.0.2.2:8000/`。
   - 如果使用真机运行，请确保手机与电脑处于同一局域网 Wi-Fi，在 App 顶部齿轮【设置】中将服务器地址修改为 `http://<电脑局域网IP>:8000/`。
4. 构建 Release APK：`cd android && ./gradlew assembleRelease`，产物在 `app/build/outputs/apk/release/app-release.apk`。

---

## 📱 交互操作指南

| 操作 | 交互效果 |
| :--- | :--- |
| **单指在屏幕上拖动** | 沿真实物理桌面水平面精确拖拽重定位 3D 手办（松手稳停不乱跑） |
| **双指捏合 / 展开** | 放大或缩小 3D 手办在现实中的比例 |
| **绕手办周围走动** | 360° 从正面、侧面与背面立体观察 3D 手办 |
| **轻触头部** | 触发摸头反应（害羞脸红、好感度提升） |
| **轻触脸颊** | 触发捏脸反应（嘟嘴傲娇、生气特效） |
| **轻触双手** | 触发牵手反应（光子共振、眨眼微笑） |
| **点击右侧「附近」** | 创建或加入共享空间，查看附近其他用户的替身与距离 |
| **校准模式轻触桌面两点** | 采集与对方相同的 A、B 参照点（相距 ≥15cm），完成空间对齐 |
| **轻触附近替身名牌** | 打开互动面板，向对方挥手 / 比心 / 打招呼 |
| **按住底部麦克风** | 实时拾音对讲，松开即刻发送语音给星野 |
| **点击顶部重放按钮** | 清除当前锚点，重新轻触桌面放置 3D 模型 |
| **点击齿轮图标** | 打开设置：服务器地址、3D 动作演出预览（一键触发全部动作/坐姿切换）与系统参数 |
