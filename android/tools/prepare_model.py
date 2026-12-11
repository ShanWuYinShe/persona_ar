#!/usr/bin/env python3
"""
将 VRM（带 VRM 扩展的 glTF 2.0 GLB）转换为 PersonaAR 可直接用 Filament gltfio 加载的 PBR 手办 GLB。

变换内容：
  1. 剥离材质上的 KHR_materials_unlit（MToon 惯例，防止标准 glTF 查看器对已烘焙明暗的贴图双重打光），
     让 Filament 用真实 PBR 光照渲染（迎光面高光随光源流动）；仅眼睛材质（名称含 EYE）保留 unlit，
     以维持手绘虹膜的锐利度。
  2. 删除 extensions.VRM（表情 / 弹簧骨 / MToon 定义，对 Filament 是死数据）。
  3. 可达性分析：删除不再被任何材质引用的 texture / image（自然剔除 Thumbnail 与 Shader_None* 等孤儿）。
  4. 重建 BIN chunk：只保留仍被 accessor / image 引用的 bufferView，紧凑排列并重新映射索引。
  5. 将 primitive 级 morph targetNames 提升到 mesh 级 extras.targetNames（gltfio 1.81 从 mesh.extras.targetNames 读取 morph 名称）。
  6. VRM 1.0（VRMC_vrm）：删除 extensionsUsed/extensionsRequired 里所有 VRMC_ 前缀项及顶层/材质/节点/primitive 上的 VRMC_* 扩展对象（如 VRMC_materials_mtoon、VRMC_node_constraint、VRMC_springBone），避免 Filament 判为未知扩展。
  7. VRM 1.0 骨骼重命名：按 VRMC_vrm.humanoid.humanBones 的 node 索引，把节点名改成 App 别名表的第一别名（J_Bip_C_Hips / J_Bip_L_UpperArm / J_Bip_R_Foot 等，见 GltfRigParser），使 Blender 风格节点名（upper_arm.L 等）也能命中。
  8. VRM 1.0 表情映射：按 VRMC_vrm.expressions.preset 的 morphTargetBinds (node,index) 找目标 morph，写成 Face.M_F00_000_00_Fcl_<App键> 形式（如 Fcl_MTH_A / Fcl_EYE_Close）并放入 mesh 级 extras.targetNames（复用第 5 步的 mesh 级位置）；源 mesh 已自带 Fcl_ 名称的 morph 原样保留，未映射者写 Fcl_EXTRA_<i>。

仅依赖 Python 3 标准库。用法：python3 prepare_model.py <输入.vrm|.glb> <输出.glb>
"""
import json
import struct
import sys


def read_glb(path):
    data = open(path, "rb").read()
    magic, version, length = struct.unpack_from("<4sII", data, 0)
    assert magic == b"glTF" and version == 2, "不是 glTF 2.0 GLB"
    assert length == len(data), "头部长度 %d != 文件长度 %d" % (length, len(data))
    off = 12
    js, bin_ = None, b""
    while off < length:
        clen, ctype = struct.unpack_from("<I4s", data, off)
        off += 8
        payload = data[off:off + clen]
        off += clen
        if ctype == b"JSON":
            js = json.loads(payload.decode("utf-8").rstrip(" \x00"))
        elif ctype == b"BIN\x00":
            bin_ = payload
    assert js is not None, "缺少 JSON chunk"
    return js, bin_


def write_glb(path, js, bin_):
    jb = json.dumps(js, separators=(",", ":"), ensure_ascii=False).encode("utf-8")
    jb += b" " * (-len(jb) % 4)
    bb = bin_ + b"\x00" * (-len(bin_) % 4)
    total = 12 + 8 + len(jb) + (8 + len(bb) if bin_ else 0)
    out = bytearray()
    out += struct.pack("<4sII", b"glTF", 2, total)
    out += struct.pack("<I4s", len(jb), b"JSON") + jb
    if bin_:
        out += struct.pack("<I4s", len(bb), b"BIN\x00") + bb
    open(path, "wb").write(out)
    return total


def for_each_texture_ref(node, fn):
    """递归遍历 material 内所有以 Texture 结尾的键，对其 {index} 字典执行 fn。"""
    if isinstance(node, dict):
        for k, v in node.items():
            if k.endswith("Texture") and isinstance(v, dict) and "index" in v:
                fn(v)
            else:
                for_each_texture_ref(v, fn)
    elif isinstance(node, list):
        for x in node:
            for_each_texture_ref(x, fn)


# VRM 1.0 humanoid 骨名 -> App 规范名（GltfRigParser.humanoidAliases 每行的第一别名）
VRM1_HUMANOID_BONE_NAMES = {
    "hips": "J_Bip_C_Hips",
    "spine": "J_Bip_C_Spine",
    "chest": "J_Bip_C_Chest",
    "upperChest": "J_Bip_C_UpperChest",
    "neck": "J_Bip_C_Neck",
    "head": "J_Bip_C_Head",
    "leftShoulder": "J_Bip_L_Shoulder",
    "leftUpperArm": "J_Bip_L_UpperArm",
    "leftLowerArm": "J_Bip_L_LowerArm",
    "leftHand": "J_Bip_L_Hand",
    "rightShoulder": "J_Bip_R_Shoulder",
    "rightUpperArm": "J_Bip_R_UpperArm",
    "rightLowerArm": "J_Bip_R_LowerArm",
    "rightHand": "J_Bip_R_Hand",
    "leftUpperLeg": "J_Bip_L_UpperLeg",
    "leftLowerLeg": "J_Bip_L_LowerLeg",
    "leftFoot": "J_Bip_L_Foot",
    "rightUpperLeg": "J_Bip_R_UpperLeg",
    "rightLowerLeg": "J_Bip_R_LowerLeg",
    "rightFoot": "J_Bip_R_Foot",
}

# VRM 1.0 expressions.preset 名 -> App morph 键（FaceRig 用 substringAfterLast("Fcl_") 取键）。
# happy/angry/sad/relaxed/surprised 在 VRM0 里同时对应 ALL_ 复合形变与 MTH_ 口型两层 morph；
# FaceRig 预设只读 BRW_/EYE_/MTH_/HA_ 系列、从不读 ALL_*，故单个 VRM1 preset 目标只写 MTH_* 主键；
# 源文件已有 ALL_* 等独立 Fcl 目标时由 apply_vrm1_morph_names 的「原样保留」分支保住，不丢层。
VRM1_PRESET_MORPH_KEYS = {
    "blink": "EYE_Close",
    "blinkLeft": "EYE_Close_L",
    "blinkRight": "EYE_Close_R",
    "aa": "MTH_A",
    "ih": "MTH_I",
    "ou": "MTH_U",
    "ee": "MTH_E",
    "oh": "MTH_O",
    "happy": "MTH_Joy",
    "angry": "MTH_Angry",
    "sad": "MTH_Sorrow",
    "relaxed": "MTH_Fun",
    "surprised": "MTH_Surprised",
    "neutral": "MTH_Neutral",
    "lookUp": "EYE_LookUp",
    "lookDown": "EYE_LookDown",
    "lookLeft": "EYE_LookLeft",
    "lookRight": "EYE_LookRight",
}

# 处理顺序：具体预设（blinkLeft/blinkRight）优先于泛化预设（blink），避免泛化名先占住单侧眨眼 morph；
# 泛化 blink 只填尚未被单侧预设占用的绑定（FaceRig 的 WINK 预设读 EYE_Close_R/EYE_Close_L）。
_VRM1_PRESET_ORDER = ["blinkLeft", "blinkRight", "blink", "aa", "ih", "ou", "ee", "oh",
                      "happy", "angry", "sad", "relaxed", "surprised", "neutral",
                      "lookUp", "lookDown", "lookLeft", "lookRight"]

# 源 mesh 已有 morph 名（无预设绑定）-> App 键的显式同义表（键为源名小写去非字母数字后的规范化形式）。
# eye_close 是双眼形变（区别于 blink_L/blink_R 单侧），无任何 preset 绑定它；FaceRig 眨眼只认 EYE_Close 单键，
# 不映射它 Seed-san 眨眼便无键可用，故显式映射；若该键已被其他 morph 占用，则加 _Alt 后缀（不静默丢弃）。仅此一项，不做猜测式模糊匹配。
_VRM1_EXISTING_NAME_KEYS = {"eyeclose": "EYE_Close"}

_VRM1_MORPH_PREFIX = "Face.M_F00_000_00_Fcl_"


def apply_vrm1_bone_names(js, vrmc):
    """按 VRMC_vrm.humanoid.humanBones 把对应节点改名为 App 规范骨名；源文件缺该骨（如 upperChest）时跳过。"""
    bones = (vrmc.get("humanoid") or {}).get("humanBones") or {}
    nodes = js.get("nodes", [])
    for bone, canonical in VRM1_HUMANOID_BONE_NAMES.items():
        entry = bones.get(bone)
        if entry is None:
            continue
        node_idx = entry.get("node") if isinstance(entry, dict) else entry
        assert isinstance(node_idx, int) and not isinstance(node_idx, bool) and 0 <= node_idx < len(nodes), \
            "VRM1 humanBones[%s] node 索引无效: %r" % (bone, entry)
        nodes[node_idx]["name"] = canonical


def apply_vrm1_morph_names(js, vrmc):
    """按 VRMC_vrm.expressions.preset 的 morphTargetBinds 写 mesh 级 extras.targetNames（Fcl_ 形式）。

    优先级：源名已含 Fcl_ 且键非空 -> 原样保留（保住 ALL_/BRW_/EYE_/MTH_/HA_ 分层）；
    否则取 preset 绑定映射；再否则查显式同义表；最后写 Fcl_EXTRA_<index> 避免空名。
    bind 定位不到 mesh/morph 时直接断言失败（不静默降级成假通过）。
    """
    preset = ((vrmc.get("expressions") or {}).get("preset") or {})
    bind_map = {}
    for preset_name in _VRM1_PRESET_ORDER:
        for bind in (preset.get(preset_name) or {}).get("morphTargetBinds") or []:
            node_idx, morph_idx = bind.get("node"), bind.get("index")
            if not isinstance(node_idx, int) or not isinstance(morph_idx, int):
                continue
            bind_map.setdefault((node_idx, morph_idx), VRM1_PRESET_MORPH_KEYS[preset_name])
    nodes = js.get("nodes", [])
    meshes = js.get("meshes", [])
    mesh_nodes = {}
    for ni, node in enumerate(nodes):
        if "mesh" in node:
            mesh_nodes.setdefault(node["mesh"], []).append(ni)

    def mesh_target_count(mesh_idx):
        return max((len(pr.get("targets") or []) for pr in meshes[mesh_idx].get("primitives", [])), default=0)

    for (node_idx, morph_idx), key in bind_map.items():
        assert 0 <= node_idx < len(nodes) and "mesh" in nodes[node_idx], \
            "VRM1 expressions bind 节点 %d 无 mesh，无法定位 morph %d (%s)" % (node_idx, morph_idx, key)
        mesh_idx = nodes[node_idx]["mesh"]
        assert 0 <= mesh_idx < len(meshes) and morph_idx < mesh_target_count(mesh_idx), \
            "VRM1 expressions bind morph 索引 %d 超出 mesh %d 的 target 数 (%s)" % (morph_idx, mesh_idx, key)

    for mi, mesh in enumerate(meshes):
        prims = mesh.get("primitives", [])
        count = mesh_target_count(mi)
        if not count:
            continue
        existing = (mesh.get("extras") or {}).get("targetNames")
        if not existing:
            for pr in prims:
                existing = (pr.get("extras") or {}).get("targetNames")
                if existing:
                    break
        existing = list(existing) if existing else []
        names = []
        for idx in range(count):
            cur = existing[idx] if idx < len(existing) else None
            if cur and "Fcl_" in cur and cur.rsplit("Fcl_", 1)[1]:
                names.append(cur)
                continue
            mapped = None
            for ni in mesh_nodes.get(mi, []):
                mapped = bind_map.get((ni, idx))
                if mapped:
                    break
            if mapped:
                names.append(_VRM1_MORPH_PREFIX + mapped)
                continue
            if cur:
                norm = "".join(ch for ch in cur.lower() if ch.isalnum())
                syn = _VRM1_EXISTING_NAME_KEYS.get(norm)
                if syn:
                    taken = {n.rsplit("Fcl_", 1)[1] for n in names if "Fcl_" in n}
                    names.append(_VRM1_MORPH_PREFIX + (syn + "_Alt" if syn in taken else syn))
                    continue
            names.append("%sEXTRA_%d" % (_VRM1_MORPH_PREFIX, idx))
        mesh.setdefault("extras", {})["targetNames"] = names


def strip_vrmc_extensions(obj):
    """递归删除所有对象 extensions 字典里的 VRMC_* 键；仅当因删除而变空时才删 extensions 本身。

    VRM0 文件不含 VRMC_ 键，故本函数对其为空操作（输出不变）。
    """
    if isinstance(obj, dict):
        ext = obj.get("extensions")
        if isinstance(ext, dict):
            dead = [k for k in ext if k.startswith("VRMC_")]
            for k in dead:
                del ext[k]
            if dead and not ext:
                del obj["extensions"]
        for v in list(obj.values()):
            strip_vrmc_extensions(v)
    elif isinstance(obj, list):
        for x in obj:
            strip_vrmc_extensions(x)


def transform(js, bin_):
    materials = js.get("materials", [])

    # 1. 材质级：剥离 unlit（眼睛例外）与 VRM 扩展，并为二次元手办注入物理 PBR 材质分层
    any_unlit_left = False
    for m in materials:
        name = m.get("name", "").upper()
        ext = m.get("extensions")
        is_eye = "EYE" in name
        if ext:
            if "KHR_materials_unlit" in ext:
                if is_eye:
                    any_unlit_left = True
                else:
                    del ext["KHR_materials_unlit"]
            if "VRM" in ext:
                del ext["VRM"]
            if not ext:
                del m["extensions"]

        # PBR 手办材质分层：根据部位映射真实的实体 PVC/树脂手办物理属性
        if not is_eye:
            pbr = m.setdefault("pbrMetallicRoughness", {})
            if "HAIR" in name:
                # 半光泽树脂漆面：迎光面产生清晰流动的"天使之环"发丝高光
                pbr["roughnessFactor"] = 0.38
                pbr["metallicFactor"] = 0.02
            elif "SKIN" in name:
                # 细腻磨砂树脂：温润微散射，杜绝死白与塑料油光
                pbr["roughnessFactor"] = 0.68
                pbr["metallicFactor"] = 0.0
            elif "SHOES" in name:
                # 注塑成型高光小皮鞋：反光扎实，与桌面接触面形成分明光影
                pbr["roughnessFactor"] = 0.28
                pbr["metallicFactor"] = 0.08
            elif "CLOTH" in name or "ONEPICE" in name:
                # 常服面料：棉织物微纤维散射
                pbr["roughnessFactor"] = 0.82
                pbr["metallicFactor"] = 0.0
            elif "MOUTH" in name:
                # 唇口微润
                pbr["roughnessFactor"] = 0.48
                pbr["metallicFactor"] = 0.0
            else:
                pbr["roughnessFactor"] = 0.70
                pbr["metallicFactor"] = 0.0

    # 2. 顶层 VRM 扩展（meta / humanoid / blendShape / secondary）
    top_ext = js.get("extensions")
    if top_ext and "VRM" in top_ext:
        del top_ext["VRM"]
        if not top_ext:
            del js["extensions"]

    # 2b. VRM 1.0（VRMC_vrm）：先用其 humanoid/expressions 改名（必须在剥离扩展之前读取），
    #     再递归剥离所有 VRMC_* 扩展对象（顶层/material/node/primitive）；VRM0 文件无 VRMC_vrm，整段为空操作。
    vrmc = top_ext.get("VRMC_vrm") if top_ext else None
    if vrmc:
        apply_vrm1_bone_names(js, vrmc)
        apply_vrm1_morph_names(js, vrmc)
    strip_vrmc_extensions(js)

    for key in ("extensionsUsed", "extensionsRequired"):
        if key in js:
            lst = [e for e in js[key] if e != "VRM" and not e.startswith("VRMC_")]
            if not any_unlit_left:
                lst = [e for e in lst if e != "KHR_materials_unlit"]
            if lst:
                js[key] = lst
            else:
                del js[key]

    # 3. 可达性：只保留仍被材质引用的 texture / image
    textures = js.get("textures", [])
    images = js.get("images", [])
    used_tex = set()
    for m in materials:
        for_each_texture_ref(m, lambda d: used_tex.add(d["index"]))
    used_img = {textures[t]["source"] for t in used_tex if "source" in textures[t]}
    tex_remap = {old: new for new, old in enumerate(sorted(used_tex))}
    img_remap = {old: new for new, old in enumerate(sorted(used_img))}
    for m in materials:
        for_each_texture_ref(m, lambda d: d.__setitem__("index", tex_remap[d["index"]]))
    js["textures"] = [textures[i] for i in sorted(used_tex)]
    js["images"] = [images[i] for i in sorted(used_img)]
    for t in js["textures"]:
        if "source" in t:
            t["source"] = img_remap[t["source"]]

    # 4. 重建 BIN：只保留被 accessor / image 引用的 bufferView
    accessors = js.get("accessors", [])
    buffer_views = js.get("bufferViews", [])
    used_bv = {a["bufferView"] for a in accessors if "bufferView" in a}
    used_bv |= {im["bufferView"] for im in js["images"] if "bufferView" in im}
    new_bin = bytearray()
    bv_remap = {}
    new_bvs = []
    for old in sorted(used_bv):
        bv = buffer_views[old]
        new_bin += b"\x00" * (-len(new_bin) % 4)
        start = bv.get("byteOffset", 0)
        chunk = bin_[start:start + bv["byteLength"]]
        assert len(chunk) == bv["byteLength"], "bufferView %d 越界" % old
        bv_remap[old] = len(new_bvs)
        nbv = dict(bv)
        nbv["byteOffset"] = len(new_bin)
        new_bvs.append(nbv)
        new_bin += chunk
    new_bin += b"\x00" * (-len(new_bin) % 4)
    for a in accessors:
        if "bufferView" in a:
            a["bufferView"] = bv_remap[a["bufferView"]]
    for im in js["images"]:
        if "bufferView" in im:
            im["bufferView"] = bv_remap[im["bufferView"]]
    js["bufferViews"] = new_bvs
    if js.get("buffers"):
        js["buffers"][0]["byteLength"] = len(new_bin)

    # 5. morph 名称位置提升：源 VRM 把名称写在 primitive.extras.targetNames，
    #    但 gltfio 1.81 从 mesh.extras.targetNames 读取 morph 名称（FilamentAsset.getMorphTargetNames），
    #    缺 mesh 级时返回等长 null 数组导致表情绑定失效。只补 mesh 级，不改 primitive 级；幂等不覆盖。
    for mesh in js.get("meshes", []):
        prims = mesh.get("primitives", [])
        names = None
        for pr in prims:
            tn = (pr.get("extras") or {}).get("targetNames")
            if tn:
                names = tn
                break
        if names:
            mesh.setdefault("extras", {})
            if not mesh["extras"].get("targetNames"):
                mesh["extras"]["targetNames"] = list(names)
    return bytes(new_bin)


def verify(path):
    js, bin_ = read_glb(path)

    def is_eye(m):
        return "EYE" in m.get("name", "").upper()

    bad = [m.get("name") for m in js["materials"] if not is_eye(m)
           and "KHR_materials_unlit" in m.get("extensions", {})]
    assert not bad, "仍有非眼睛材质带 unlit: %s" % bad
    assert "VRM" not in js.get("extensionsUsed", []), "extensionsUsed 仍含 VRM"
    assert "VRM" not in js.get("extensions", {}), "顶层 VRM 扩展仍存在"
    assert not any(e.startswith("VRMC_") for e in js.get("extensionsUsed", [])), "extensionsUsed 仍含 VRMC_ 扩展"
    assert not any(e.startswith("VRMC_") for e in js.get("extensionsRequired", [])), "extensionsRequired 仍含 VRMC_ 扩展"
    assert not any(k.startswith("VRMC_") for k in js.get("extensions", {})), "顶层 VRMC_ 扩展仍存在"

    def _has_vrmc_ext(o):
        if isinstance(o, dict):
            ext = o.get("extensions")
            if isinstance(ext, dict) and any(k.startswith("VRMC_") for k in ext):
                return True
            return any(_has_vrmc_ext(v) for v in o.values())
        if isinstance(o, list):
            return any(_has_vrmc_ext(x) for x in o)
        return False

    assert not _has_vrmc_ext(js), "仍有 VRMC_ 扩展残留（material/node/primitive 等）"
    assert not any(im.get("name") == "Thumbnail" for im in js.get("images", [])), "Thumbnail 未删除"
    nbv = len(js["bufferViews"])
    for a in js.get("accessors", []):
        if "bufferView" in a:
            assert a["bufferView"] < nbv, "accessor bufferView 越界"
    for im in js.get("images", []):
        if "bufferView" in im:
            assert im["bufferView"] < nbv, "image bufferView 越界"
    assert len(bin_) == js["buffers"][0]["byteLength"], "BIN 长度与 buffers[0].byteLength 不一致"
    for bv in js["bufferViews"]:
        assert bv["byteOffset"] + bv["byteLength"] <= len(bin_), "bufferView 越界"
    for m in js["materials"]:
        for_each_texture_ref(m, lambda d: (_ for _ in ()).throw(AssertionError("texture 索引越界"))
                             if d["index"] >= len(js["textures"]) else None)
        if not is_eye(m):
            pbr = m.get("pbrMetallicRoughness", {})
            rf = pbr.get("roughnessFactor", 1.0)
            mf = pbr.get("metallicFactor", 0.0)
            assert 0.0 <= rf <= 1.0, f"粗糙度越界: {rf}"
            assert 0.0 <= mf <= 1.0, f"金属度越界: {mf}"
    return js, bin_


def summary(tag, js, n):
    print("[%s] bytes=%d materials=%d textures=%d images=%d meshes=%d nodes=%d skins=%d bufferViews=%d" % (
        tag, n, len(js.get("materials", [])), len(js.get("textures", [])), len(js.get("images", [])),
        len(js.get("meshes", [])), len(js.get("nodes", [])), len(js.get("skins", [])),
        len(js.get("bufferViews", []))))


def main():
    if len(sys.argv) != 3:
        print(__doc__)
        sys.exit(2)
    src, dst = sys.argv[1], sys.argv[2]
    js, bin_ = read_glb(src)

    # 许可证：从源文件 VRM meta 原样读出（第一手来源），供操作者核对后再入库
    meta = (js.get("extensions", {}).get("VRM") or {}).get("meta", {})
    if meta:
        print("[源文件 VRM meta 许可证字段]")
        for k in ("title", "author", "allowedUserName", "commercialUssageName",
                  "modificationPermissionName", "licenseName", "otherLicenseUrl"):
            if k in meta:
                print("  %s: %s" % (k, meta[k]))

    # VRM 1.0 许可证：同理从 VRMC_vrm.meta 原样读出（authors/creditNotation 等）供操作者核对
    meta1 = (js.get("extensions", {}).get("VRMC_vrm") or {}).get("meta", {})
    if meta1:
        print("[源文件 VRMC_vrm meta 许可证字段]")
        for k in ("name", "authors", "creditNotation", "licenseUrl", "version"):
            if k in meta1:
                print("  %s: %s" % (k, meta1[k]))

    summary("变换前", js, len(open(src, "rb").read()))
    new_bin = transform(js, bin_)
    write_glb(dst, js, new_bin)
    js2, _ = verify(dst)
    summary("变换后", js2, len(open(dst, "rb").read()))
    print("[自检通过]", dst)


if __name__ == "__main__":
    main()
