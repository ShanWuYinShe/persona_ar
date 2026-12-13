# PersonaAR 项目规范 (AGENTS.md)

## 项目架构与技术栈
- 根目录包含两个核心组件：
  - `android/`: Android AR 客户端，基于 Kotlin、Jetpack Compose、CameraX、ARCore。
  - `server/`: 专属情感大脑服务，基于 Go（版本以 `server/go.mod` 的 `go` 行为准）、Gin Web Framework、Gorilla WebSocket、磁盘 SHA256 TTS 缓存与长期记忆持久化。
- 部署：根目录提供 `docker-compose.yml` 容器化编排。

## Android 构建工具链（三者版本必须两两在官方测试范围内）
- Gradle `9.6.0`（wrapper 固定）、AGP `9.3.1`、Kotlin `2.4.21`，运行在 JDK 17+（CI 用 17，本机可用 Android Studio 自带 JBR）。
- AGP 9 起 Kotlin 编译内置于 AGP：模块**不再**应用 `org.jetbrains.kotlin.android`；Kotlin 版本由根 `build.gradle.kts` 的 `buildscript { classpath("org.jetbrains.kotlin:kotlin-gradle-plugin:2.4.21") }` 指定。
- `buildFeatures.compose = true` 时**必须**应用 `org.jetbrains.kotlin.plugin.compose`（版本与 KGP 一致）；不再使用 `kotlinCompilerExtensionVersion` / `kotlinOptions`，jvmTarget 跟随 `compileOptions.targetCompatibility`。
- `compileSdk = 37`：Filament 1.81 的 AAR 声明 `minCompileSdk=37`；SDK 仓库只发布次版本命名的 `platforms;android-37.0`（无 `platforms;android-37`），故 AGP 需 ≥ 8.9，CI 需显式 `sdkmanager --install platforms;android-37.0`。
- App 固定竖屏：`MainActivity` 使用 `screenOrientation="portrait"`，并保留 `orientation|screenSize|screenLayout|keyboardHidden` 的 `configChanges`，旋转屏幕时 Activity 不重建、界面方向不变；华为 AR Engine 的 display rotation 恒为 0，相机背景 UV 只做水平翻转（`vUv = vec2(1.0 - aUv.x, aUv.y)`），不要翻 v（会上下颠倒）；真机用可读文字截图核对。

## 3D 手办渲染管线（Filament）
- 渲染层：`com.persona.ar.character.filament` — `FilamentEngineHolder`（进程级 Engine）、`FigureScene`（每视图场景/相机/双光源/IBL/接触阴影）、`FilamentFigureView`（Compose + TextureView + Choreographer 渲染循环 + GPU 拾取）。
- 选 **Filament 1.81.0**（`filament-android` / `gltfio-android` / `filament-utils-android`）：其绑定依赖 `kotlin-stdlib 2.4.0`，须配 Kotlin ≥ 2.3。
- 光照：**世界锁定方向光**（台灯，唯一投影光源）+ **相机同轴点光源**（弱闪光灯补光，物理 1/r² 衰减，不投影）+ **动态 IBL 2-Band 球谐 + 5-Mip 环境反射立方体贴图**（实时反映 6 方向天顶、桌面底面与左右环境光色）；曝光按环境照度映射 EV100；光学后处理集成 **ACES 电影级色彩分级**、**Bloom 高光微晕**、**PCSS 接触硬化柔和阴影** 与 **时间性抖动抗色带**。
- 接触阴影：`android/app/src/main/materials/shadow_catcher.mat` 经 matc 编译为 `assets/materials/shadow_catcher.filamat`（`unlit` + `shadowMultiplier` + `transparent`），**仅支持方向光阴影**；顶点需 `position` + `tangents`。
- 3D 资产：`assets/models/<persona>/figure.glb`，由 `android/tools/prepare_model.py` 从 VRM 转换（剥离非眼睛 `KHR_materials_unlit` 注入头发/皮肤/鞋履/常服分层 PBR 粗糙度与金属度，眼睛材质保留 unlit；删 VRM 扩展与孤儿贴图）。全角色统一使用 `GLTF_3D` 渲染（无 2.5D 渲染分支）。
- **手办尺寸归一化（文件层）**：所有入库模型必须先用 `android/tools/normalize_model.py` 处理——统一缩放到 **1.00m 高、脚底 y=0、水平居中**（新增 `NormalizedRoot` 节点承载缩放/平移），并**重算全部 morph target 的 min/max**（个别源文件带 1e37 级脏值，会把 Filament 包围盒撑大）。模型包发布在 `models-v2`，清单 `remoteUrl/remoteSha256/remoteBytes` 必须与包内文件一致。App 侧 `FigureScene.installAsset` 仍优先用 `GltfBounds.figureHeightMeters` 自算高度（不读 morph），远处按 `FigureSizingMath.distanceBoost` 最多放大 3 倍；地面光环用同一倍数。
- **拖拽松手落点**：松手时以拖拽终点（`dragWorld`）为准直接固定视觉锚点，不得再用松手屏幕点做一次 `hitTest` 重新 `placeLocked`——旧实现不带抓取偏移、会按指尖命中点重放，表现为「松手后弹回原处或跳位置」。
- 模型入库前必须核实并记录许可证（见 `assets/models/hoshino/README.md`）；禁止提交未核实许可证的模型。
- 骨骼姿态修正：Filament `TransformManager` 矩阵是相对父节点的完整 4×4，旋转必须按 `T · R` 重组（不能 `R · restMatrix`，否则绕原点旋转把骨骼甩飞）。
- 骨骼动画（`com.persona.ar.character.animation`）：`GltfRigParser` 从 GLB 读取节点层级 / skins / inverseBindMatrices；`FigureAnimator` 叠加体态（站姿 / 桌沿垂腿坐）、待机呼吸、情绪体态、全部 `ActionType`（WAVE/NOD/SHAKE_HEAD/BOW/JUMP/POUT/BLUSH/YAWN/SLEEP/SMUG/SIT）、4 种触摸反应与面部表情；`PoseSolver` 做 FK 并按 gltfio 同款公式算蒙皮矩阵。
- **gltfio 1.81 起蒙皮矩阵不再从 TransformManager 自动推导**：必须每帧 `RenderableManager.setBonesAsMatrices(rci, bones)` 显式上传 `inverse(renderableWorld) · jointWorld · inverseBindMatrix`，否则模型永远停在 T-pose（表现就是「手臂放不下来 / 动作不生效」）。
- 表情与口型：Face 网格带 VRM morph（`ALL_/BRW_/EYE_/MTH_*`），用 `RenderableManager.setMorphWeights` 驱动表情预设、随机眨眼与 `MTH_A` 口型；口型振幅来自 `AudioPlayer` 的 `Visualizer` 真实音频 RMS，失败时回退模拟波形。
- 动作时序：时长统一定义在 `ActionTiming`；`PersonaViewModel` 以 `System.nanoTime()` 记录动作开始时刻，`FigureScene` 用 Choreographer 帧时间计算进度，动作播完自动回落 IDLE。设置页「3D 动作演出预览」是所有动作的真机回归入口。
- 3D 蒙皮/表情/动作相关改动必须在 JVM 单测（`android/app/src/test/.../animation`）覆盖纯数学与动画曲线，`./gradlew :app:testDebugUnitTest` 全绿；CI 已加入该任务。
- **桌面平面地标 6DoF 定位**（`ar/PlanarPoseSolver.kt`）：`KeyframeVisualTracker` 输出关键帧 RANSAC 内点特征，`UniversalSensorSurfaceTracker` 在换帧时用当前位姿把关键帧特征反投影到桌面平面（`SpatialMath3D.backProjectScreenToPlane`）建立固定 3D 地标；之后每帧用 `C × d = X × d` 线性最小二乘解相机位置，不依赖帧间尺度递推。改动必须保留「无特征观测回退旧射线-尺度融合」的兼容路径，并通过 `PlanarPoseSolverTest` 与 `UniversalSensorSurfaceTrackerTest` 的往返轨迹回归（沿圆弧去返后相机位置与模型投影回到起点）。
- **出画方位箭头**（`ui/components/SpatialDirectionIndicator.kt`）：`ARSpatialAnchor` 的 `bearingDegrees`/`elevationDegrees` 必须由 `SpatialMath3D.computeViewDirectionAngles` 按当前相机 `right/up/forward` 基计算，**画面中心为 0°**（不是世界水平仰角）；目标点取模型视觉中心（脚底上方 `SpatialMath3D.MODEL_CENTER_HEIGHT_METERS = 0.11m`），距离仍按脚底锚点。手机俯仰/侧倾时仰角正负必须跟随屏幕：目标在画面中心上方显示「略高于视线」，不得因世界水平角反成「下方」。角度文案保留一位小数；箭头 `uy = -sin(elevation)`，不要再用固定 1.35 倍夸张系数。箭头与信息胶囊**固定在屏幕正中央**（不贴边），只旋转方向，避免被边缘与悬浮按钮遮挡。组件不拦截触摸，旧「左/右 + 度数」提示不得重新出现。设置页提供「出画方位提示 / 状态引导提示 / 附近替身名牌」三个持久化开关，主界面右侧「沉浸」一键隐藏全部 HUD，沉浸态保留右上角「退出沉浸」。
- **拖拽移动模型（交互跟手）**（`ar/HuaweiAREngineSession.kt`、`ar/UniversalSensorSurfaceTracker.kt`、`ar/ARCoreOverlay.kt`）：
  - 华为通道 `HuaweiAREngineSession.dragTo()` 必须在事件内立即把新世界坐标写回 `_spatialAnchor`，不得只写 `dragWorld` 等下一帧相机回调 → 等待回调最多 33ms，手感为「拖不动/有阻尼」；通用通道 `UniversalSensorSurfaceTracker.dragTo()` 在同一调用内同步更新世界锚点与 `_spatialAnchor`
  - 两条通道拖拽必须带抓取偏移：`beginDrag()` 记录按下点对应落点与模型当前位置之差（`dragGrabOffsetX/Z`），`dragTo()` 持续加上该偏移，不得把模型脚底直接放到手指射线上 → 保证抓哪跟哪
  - 起拖判定不得引入额外平滑/插值：只有长按（`MODEL_LONG_PRESS_MS = 400ms`）成立后才进入拖动，轻点与快速滑动都不移动模型；长按成立后移动 1:1 跟手、无阈值。调整长按时长必须有真机手感依据。

## 共享物理空间（Space）
- 服务端位于 `server/internal/space`，路由前缀 `/api/v1/space`：创建/加入/离开房间、两点评分校准、位姿 WS 广播（10Hz 节流）与成员互动转发；房间数据为内存态，空房 TTL 回收。
- 单替身约束：同一稳定安装用户（`user_id`）同时只能有一个在场替身；客户端用安装级 UUID 上报，服务端跨房间校验并返回 409 `ErrUserAlreadyDeployed`。同一用户离开/断线移除后才可重新加入。
- 坐标约定：**客户端上报本地 AR 世界位姿**，服务端持有每人的 local→room 相似变换并广播 room 坐标；客户端渲染远端替身时用 `SpaceMath.roomToLocal` 逆变换。禁止客户端先 `localToRoom` 再上报（会二次变换，替身与距离全部搬错）。
- 校准：房主与访客在地面/桌面上依次轻触**同一对物理参照点**（相距 ≥15cm）；`calibrated` 仅在房主与至少一名访客都提交后为 true，`self.transform` 是本人 local→room 变换。未 `calibrated` 时服务端可能回退广播本地坐标，客户端**不得**渲染远端替身或显示精确距离。
- 远端替身实现：`FigureScene` 在唯一场景内维护最多 `MAX_REMOTE_FIGURES=2` 个远端实例，由 `RemoteFigureGroup` 管理；所有远端共用一份基础 GLB（`AssetLoader.createInstancedAsset` 一次创建 2 个实例），每个实例有自己的 root / `MaterialInstance` / `PoseSolver` / `FigureAnimator`，共享 Renderer/SwapChain/相机/灯光/IBL。**禁止**为远端创建第二个 `FigureScene`/Renderer（多 SwapChain 在部分机型 `beginFrame` 持续失败、画面冻结首帧）。远端基础 GLB 在 IO 线程解析、主线程创建实例；按 persona 只替换 5 张关键贴图（EyeIris / Hair_00_03 / Body / Onepiece / Shoes，256px + mipmap）和 hair/brow/eyelash `baseColorFactor`，不加载第二份完整 GLB。**关键坑**：instanced asset 的 `FilamentAsset.getEntities()` 返回全部实例实体（2×162=324）；按 mesh 名字绑定骨骼必须用默认实例 `asset.getInstance().getEntities()`（162）的索引映射，否则骨骼矩阵上传到错误实例，远端停在 T-pose。本机手办仍用独立的 `createAsset` 资产，**不要**把远端实例挂到本机资产上（会污染本机实例/骨骼绑定）。空闲 10Hz、动作 15Hz 更新骨骼，关闭表情 morph 与阴影投射，视野外 `scale=0` 参与剔除，离开房间释放共享资产与资源加载器。**不要**再退回 Canvas 全息替身。
- 名牌/地面环坐标：Filament 视图的屏幕 X 与 `SpatialMath3D.projectWorldToScreen` 符号相反（同一远端模型实测渲染 x≈0.24、投影/未镜像名牌 x≈0.76）；名牌与地面环必须用 `1 - footNormX` 对齐同场景 3D 模型，不要直接用 head/foot 投影摆名牌。
- 远端性能预算：旧「每替身完整 GLB」约 175MB/替身 Graphics 显存；新「单 GLB + 2 实例 + 贴图覆盖」在 YAL-AL50 实测 2 个替身 `dumpsys meminfo` Graphics 602MB（旧 740MB）、`dumpsys gfxinfo` 50th 46ms（旧 40ms），显存降约 138MB，帧时间增加约 6ms。超过 2 个或需要更高画质时，应先做远端专用低模/无纹理 LOD，不能直接叠加完整 GLB；实例化复用解决了资产重复，但每实例材质覆盖与 256px 贴图仍有固定成本。
- 互动：WebSocket `interact` 的 kind 白名单为 `wave` / `heart` / `greet` / `nod`，服务端转发给目标与发送者；客户端本地用 `ActionType.WAVE/BLUSH/BOW/NOD` 播放替身反馈。
- 对战 v1（`server/internal/space/battle.go`）：房主发 `battle_start` 开战；房间只有 1 人时进入单人练习模式，2 人及以上为竞技对战，全员 100 血。`battle_action {action:"attack"|"guard", target_id}`，普通攻击基础伤害 14、冷却 900ms，格挡 2s 内伤害减半、冷却 5s；服务端裁定后广播 `battle` 帧（`kind=started|hit|down|dummy_down|ended|guard`，`hps` 全量血量）。竞技模式血量归零判负、仅剩 1 人存活时自动结束并在 `ended` 帧带 `winner_id`；成员退出时自动裁定剩余存活者获胜。练习模式不判胜负、不自动结束：攻击忽略 `target_id`，伤害打到 100 血训练木桩（`dummy_hp`，每帧全量下发），木桩归零时重置满血并广播 `dummy_down`；格挡只作动作练习。练习开局后第二人加入不自动切换模式，需房主结束本局再开一局。`battle_end` 由房主提前结束。客户端 `SpaceSnapshot.battle` 为当前战斗状态（`active`/`practice`/`dummy_hp`/`hps`/`winner_id`）；练习模式 UI 展示「训练模式（单人）」、木桩血条与不要求选目标的「攻击木桩」按钮。
- 测试：服务端相关用例在 `server/internal/space/hub_test.go`、`server/internal/space/battle_test.go`、`server/internal/test/space_test.go`，本地按受影响包执行（如 `cd server && go test -v ./internal/space/...`），全量由 CI；Android `SpaceMathTest`、`SpaceModelsTest`、`SpaceBattleTest`、`SpaceUiStateBattleTest`、`SpatialDirectionIndicatorTest`、`RemoteAvatarSpecTest` 随 `:app:testDebugUnitTest` 一起跑。

## 语音合成（TTS）
- 默认 `TTS_PROVIDER=edge`：使用微软 Edge 在线神经网络语音（免费、无需 key），Go 依赖 `github.com/wujunwei928/edge-tts-go` 固定在包含 Sec-MS-GEC v2 修复的主分支提交（旧 tag 的 v1 令牌会被服务端 403 拒绝，升级前先跑一次真实网络冒烟）。
- 情绪韵律（rate/pitch/volume）与好感度微调集中在 `server/internal/tts/prosody.go`；合成前文本清洗在 `text_clean.go`（只影响语音，不改动返回给客户端的显示文本）。
- 缓存目录 `server/data/tts_cache/v2/<provider>/<format>/`，key 含 voice/emotion/rate/pitch/volume/清洗后文本；OpenAI 兼容模式还含 base_url/model/voice，切换音色或模型后不会复用旧音频。命中前校验文件大小与音频头，损坏或旧版假缓存自动清理。合成失败必须返回 `nil` 让客户端回退端侧 TTS，**禁止返回占位假音频**。
- 可选 `TTS_PROVIDER=openai` + `TTS_BASE_URL/TTS_API_KEY/TTS_MODEL/TTS_OPENAI_VOICE` 接入 OpenAI 兼容 `/audio/speech`；未配置 key 自动回退 edge。容器需出网访问 `speech.platform.bing.com`，受限网络用 `TTS_PROXY` 注入代理。

## 验证分工与秒级检查
- 重任务（全量构建、打包、全量测试、E2E、Docker 镜像构建）由 GitHub Actions 执行，不在本地执行。
- 本地秒级验证命令（只跑受影响包/文件，全量由 CI）：
  - 后端单元测试：`cd server && go test -v ./internal/space/...`（按改动范围替换包路径；全量 `go test -race -v ./...` 由 CI 的 `test-server` 执行）
  - Go 格式与静态检查：`gofmt -l server/`（有输出即需 `gofmt -w`）与 `cd server && go vet ./...`；CI 已包含 gofmt 与 go vet 门禁（失败即红），本地仍应在提交前秒级执行一遍以便快速定位
  - 文档/skill 规范：`~/.agents/bin/skill-lint --all`（只校验 skill 与 AGENTS.md，不替代 gofmt/go vet；必须 ERROR=0）

## 设备选择与走查证据（真机优先）
- 测试/走查 Android 客户端前先枚举设备：`adb` 不在本机 PATH，先 `export ANDROID_HOME=$HOME/Library/Android/sdk`，用 `$ANDROID_HOME/platform-tools/adb devices -l` 枚举，状态为 `device` 的设备才可用；有符合条件的真机时一律用真机，只有没有合格真机才用模拟器，并记录原因。完整判定流程（连接状态、版本/ABI、形态能力、数据安全）见用户级 skill `android-emulator-debug`，本节只写 persona_ar 专属判据。
- Android 模拟器执行端以用户级 `android-emulator-debug`/`local-environment` 的现行口径为准（本机当前为 Windows 原生 AVD + `win-adb`）；不要用 Mac 的 `adb` 连模拟器，除非执行端已迁回本机。
- persona_ar 专属判据：可安装机型要求 `minSdk 26`（见 `android/app/build.gradle.kts`），ABI 需与打包产物匹配；ARCore 为可选能力（`android.hardware.camera.ar` 声明 `required="false"`、`com.google.ar.core` 为 `optional`），无 ARCore / 无 GMS 设备自动使用基于 IMU 与稀疏光流的 6DoF `UniversalSensorSurfaceTracker`。因此「ARCore 物理平面检测 / 空间锚定」的验收必须在支持 ARCore 的真机上：`$ANDROID_HOME/platform-tools/adb -s <serial> shell pm list features | grep android.hardware.camera.ar` 有输出，且应用内 `ArCoreApk.checkAvailability()` 返回支持；`$ANDROID_HOME/platform-tools/adb -s <serial> logcat` 出现 `ARSessionManager` 的 Universal Sensor 日志即说明走的是通用视觉-惯性路径。Filament 3D 渲染与光影融合、6DoF 拖拽定位、动作表情与语音交互可在普通真机验证。
- 走查记录与 PR 证据必须写明设备型号 + 系统版本 + serial（模拟器写 AVD/实例名），启动/安装/截图等命令固定带 `-s <serial>`；模拟器与降级路径的结论不得当作 ARCore 真机结论。
- **走查前后必须复位设备**：改系统设置前先记录原值（如 `adb shell settings get system screen_brightness`），结束时把亮度调回、`am force-stop` 停掉被测 App、`input keyevent 223` 熄屏，并恢复无线/飞行模式等原有开关；**不要保留高亮屏与相机预览常驻**——实测 60% 电量在最大亮度 + AR 预览下约 5 小时会被耗尽，会导致后续验证被迫中断。

## 敏感凭据规范
- 任何真实 API Token（如 `LLM_API_KEY`）严禁写入代码、文档、commit 记录或日志；统一通过环境变量或 `.env` 注入。

## PR 证据图
- UI 改动的 Before/After 截图用 `gh` 的 `--attach` 上传，**不提交进仓库**（`.github/pr-evidence/` 不得重建）。
- 大小上限以 GitHub 附件为准：图片 10MB / 视频 100MB / 单次 50 个。
- 压缩（可选，只为加载速度）：`~/.agents/bin/pr-evidence` 的 `shrink`；上传：`gh pr create --body-file <正文> --attach 'before.png#改前' --attach 'after.png#改后'`。
- 建完 PR 用 `pr-evidence check --body <正文> --post` 复核附件地址真实可访问。
