# CC0 模型来源（VRoid 官方样例）

本页记录随仓库入库的 8 个 VRoid 官方 CC0 样例模型（经 VRM → GLB 转换）的来源、许可证核实与转换统计。现有角色（hoshino / airi / cyber_k / luna）的资产与许可证记录不在本页维护范围，见各自目录。

## 许可证核实

每个源 VRM 的 meta 许可证字段由转换脚本 `android/tools/prepare_model.py` 直接读出并在转换日志中打印，本批 8 个均为：

```
allowedUserName: Everyone
commercialUssageName: Allow
licenseName: CC0
```

即 CC0（公有领域贡献），可随仓库分发；作者字段统一记为 VRoid Project (pixiv Inc.)，与各 `*.persona.json` 的 `author` 一致。

## 角色性别（以 VRoid 官方资料为准）

- `sakurada_fumiriya`：VRoid 官方「男性素体」示例角色（male），商店描述必须写「少年」，不得写「少女」。
- `sendagaya_shibu` / `sendagaya_shino` / `darkness_shibu` / `vivi` / `victoria_rubin`：官方资料均为女性；`hair_sample_female` / `hair_sample_male` 按名称区分。
- 新增角色时必须核对 VRoid 官方角色页，再写 `description` 与 `tags`。

## 转换命令

```bash
python3 android/tools/prepare_model.py "<源 .vrm>" "<产物 .glb>"
```

逐个命令（源为本地转换工作区的原始 VRM，产物为入库的 `figure.glb`）：

| persona id | 转换命令 |
|---|---|
| vivi | `python3 android/tools/prepare_model.py ".workwork/model-sources/raw/Vivi.vrm" ".workwork/model-convert/batchA/Vivi.glb"` |
| victoria_rubin | `python3 android/tools/prepare_model.py ".workwork/model-sources/raw/Victoria_Rubin.vrm" ".workwork/model-convert/batchA/Victoria_Rubin.glb"` |
| sendagaya_shino | `python3 android/tools/prepare_model.py ".workwork/model-sources/raw/Sendagaya_Shino.vrm" ".workwork/model-convert/batchA/Sendagaya_Shino.glb"` |
| sendagaya_shibu | `python3 android/tools/prepare_model.py ".workwork/model-sources/raw/Sendagaya_Shibu.vrm" ".workwork/model-convert/batchA/Sendagaya_Shibu.glb"` |
| sakurada_fumiriya | `python3 android/tools/prepare_model.py ".workwork/model-sources/raw/Sakurada_Fumiriya.vrm" ".workwork/model-convert/batchB/Sakurada_Fumiriya.glb"` |
| darkness_shibu | `python3 android/tools/prepare_model.py ".workwork/model-sources/raw/Darkness_Shibu.vrm" ".workwork/model-convert/batchB/Darkness_Shibu.glb"` |
| hair_sample_female | `python3 android/tools/prepare_model.py ".workwork/model-sources/raw/HairSample_Female.vrm" ".workwork/model-convert/batchB/HairSample_Female.glb"` |
| hair_sample_male | `python3 android/tools/prepare_model.py ".workwork/model-sources/raw/HairSample_Male.vrm" ".workwork/model-convert/batchB/HairSample_Male.glb"` |

入库时仅把转换产物复制到 `android/app/src/main/assets/models/<id>/figure.glb`，并新增同名 `<id>.persona.json`；未改动任何 Kotlin 代码或现有角色资产。`prepare_model.py` 现同时支持 VRM 1.0（`VRMC_vrm`）：剥离 `VRMC_*` 扩展、按 `humanBones` 重命名人形骨骼、按 `expressions.preset` 绑定写 mesh 级 `extras.targetNames`（`Fcl_` 键）；VRM 1.0 模型入库前仍需单独核实许可证，未随本批入库。

## 统计（来自 batchA/batchB report.json）

| id | 源文件 (batch) | 源 bytes | GLB bytes | nodes | joints（每 skin） | meshes | materials | textures | morph distinct 目标数 | licenseName |
|---|---|---|---|---|---|---|---|---|---|---|
| vivi | Vivi.glb (batchA) | 18089136 | 15192548 | 157 | 152 | 3 | 16 | 23 | 41 | CC0 |
| victoria_rubin | Victoria_Rubin.glb (batchA) | 15479480 | 13206180 | 167 | 162 | 3 | 16 | 23 | 41 | CC0 |
| sendagaya_shino | Sendagaya_Shino.glb (batchA) | 15074328 | 12296416 | 153 | 148 | 3 | 17 | 25 | 41 | CC0 |
| sendagaya_shibu | Sendagaya_Shibu.glb (batchA) | 17049284 | 14292064 | 134 | 129 | 3 | 17 | 25 | 41 | CC0 |
| sakurada_fumiriya | Sakurada_Fumiriya.glb (batchB) | 19342280 | 16215816 | 112 | 107 | 3 | 17 | 24 | 39 | CC0 |
| darkness_shibu | Darkness_Shibu.glb (batchB) | 20423112 | 17386316 | 154 | 149 | 3 | 15 | 22 | 41 | CC0 |
| hair_sample_female | HairSample_Female.glb (batchB) | 17518216 | 14755304 | 124 | 119 | 3 | 14 | 20 | 41 | CC0 |
| hair_sample_male | HairSample_Male.glb (batchB) | 18481892 | 15670888 | 96 | 91 | 3 | 14 | 20 | 39 | CC0 |

说明：joints 为每个 skin 的关节数（本批每模型 3 个 skin，joint 数一致）；morph distinct 目标数为 Face 网格的去重 morph target 数（主要为 ALL_/BRW_/EYE_/MTH_ 表情/口型，具体见各批 report.json）。

## 运行时下载

所有角色模型在入库前统一归一化：高度 1.00m、脚底位于原点平面、水平居中，并重算表情形态的包围盒数据。App 内按 22cm 手办尺寸呈现。

8 个 CC0 角色模型按需下载，单模型体积约 5–7 MiB，来源均为 VRoid 官方样例（CC0）：

- 模型包发布地址：GitHub Release `models-v1`（仓库公开）
- 每个角色的 persona.json 带 remoteUrl / remoteSha256 / remoteBytes，客户端下载后校验 SHA-256 与字节数，再原子落盘到 filesDir/models/<id>/figure.glb
- 下载与删除入口在「伙伴 → 契约工坊商城」：未安装显示「下载 · X MB」，已安装可删除

### 模型处理

- 贴图缩放至 1024，不透明贴图转 JPEG q88，法线与眼睛贴图保持原样
- 几何按部位自适应精简：面部（带 41/39 个表情 morph）整网不动，手指 0.80、躯干/衣物 0.55、腿脚 0.50
- 结构校验：joints 顺序、IBM、Face 顶点属性与 morph 目标逐值零差，扩展仍仅 KHR_materials_unlit
