#!/usr/bin/env python3
"""把外部生成的 GLB 手办归一化到 PersonaAR 渲染管线的约束，纯 Python 标准库实现。

管线约束（由既有 VRM 资产与 PoseSolver 的 `local = restR * authored` 组合方式决定）：
  1. 模型朝向 -Z（正脸朝 -Z，马尾/后发在 +Z）；
  2. 静置姿态为 T-pose（左右上臂沿 -X / +X 水平伸展），脚底在 y=0。

归一化做两件事，都只改节点静置旋转、不动蒙皮权重与 inverseBind：
  A. 场景根节点左乘 180° 偏航（把 +Z 朝向翻到 -Z）；
  B. 左右 UpperArm 各叠一个最短弧旋转，把 A-pose 上臂抬到水平 T-pose。

为什么要改静置旋转而不是在 Kotlin 侧加偏移：动作层是 `local = restR * authored`，
所有动作角度都按 T-pose 基准调过；把差异固化进资产后，动画代码与单测零改动。

用法：
  python3 android/tools/normalize_figure_glb.py <input.glb> <output.glb>
"""

import json
import math
import struct
import sys


# ---------------------------------------------------------------- quaternion

def qmul(a, b):
    ax, ay, az, aw = a
    bx, by, bz, bw = b
    return (
        aw * bx + ax * bw + ay * bz - az * by,
        aw * by - ax * bz + ay * bw + az * bx,
        aw * bz + ax * by - ay * bx + az * bw,
        aw * bw - ax * bx - ay * by - az * bz,
    )


def qconj(q):
    return (-q[0], -q[1], -q[2], q[3])


def qnorm(q):
    n = math.sqrt(sum(v * v for v in q)) or 1.0
    return tuple(v / n for v in q)


def qaxis(axis, degrees):
    x, y, z = axis
    n = math.sqrt(x * x + y * y + z * z) or 1.0
    half = math.radians(degrees) * 0.5
    s = math.sin(half)
    return (x / n * s, y / n * s, z / n * s, math.cos(half))


def qshortest_arc(frm, to):
    fx, fy, fz = frm
    tx, ty, tz = to
    dot = fx * tx + fy * ty + fz * tz
    if dot > 0.999999:
        return (0.0, 0.0, 0.0, 1.0)
    if dot < -0.999999:
        axis = (-fy, fx, 0.0) if abs(fx) < 0.9 else (0.0, -fz, fy)
        return qnorm(qaxis(axis, 180.0))
    cx = fy * tz - fz * ty
    cy = fz * tx - fx * tz
    cz = fx * ty - fy * tx
    return qnorm((cx, cy, cz, 1.0 + dot))


def qmat3(q):
    x, y, z, w = q
    return [
        [1 - 2 * (y * y + z * z), 2 * (x * y - z * w), 2 * (x * z + y * w)],
        [2 * (x * y + z * w), 1 - 2 * (x * x + z * z), 2 * (y * z - x * w)],
        [2 * (x * z - y * w), 2 * (y * z + x * w), 1 - 2 * (x * x + y * y)],
    ]


def mat3_q(m):
    trace = m[0][0] + m[1][1] + m[2][2]
    if trace > 0:
        s = math.sqrt(trace + 1.0) * 2
        q = ((m[2][1] - m[1][2]) / s, (m[0][2] - m[2][0]) / s, (m[1][0] - m[0][1]) / s, 0.25 * s)
    elif m[0][0] > m[1][1] and m[0][0] > m[2][2]:
        s = math.sqrt(1.0 + m[0][0] - m[1][1] - m[2][2]) * 2
        q = (0.25 * s, (m[0][1] + m[1][0]) / s, (m[0][2] + m[2][0]) / s, (m[2][1] - m[1][2]) / s)
    elif m[1][1] > m[2][2]:
        s = math.sqrt(1.0 + m[1][1] - m[0][0] - m[2][2]) * 2
        q = ((m[0][1] + m[1][0]) / s, 0.25 * s, (m[1][2] + m[2][1]) / s, (m[0][2] - m[2][0]) / s)
    else:
        s = math.sqrt(1.0 + m[2][2] - m[0][0] - m[1][1]) * 2
        q = ((m[0][2] + m[2][0]) / s, (m[1][2] + m[2][1]) / s, 0.25 * s, (m[1][0] - m[0][1]) / s)
    return qnorm(q)


# ------------------------------------------------------------------ transformers

def trs_matrix(node):
    t = node.get('translation', [0.0, 0.0, 0.0])
    q = tuple(node.get('rotation', [0.0, 0.0, 0.0, 1.0]))
    s = node.get('scale', [1.0, 1.0, 1.0])
    R = qmat3(q)

    m = [[0.0] * 4 for _ in range(4)]
    for i in range(3):
        for j in range(3):
            m[i][j] = R[i][j] * s[j]
        m[i][3] = t[i]
    m[3][3] = 1.0
    return m


def mat_mul(a, b):
    return [[sum(a[i][k] * b[k][j] for k in range(4)) for j in range(4)] for i in range(4)]


def world_transforms(js):
    nodes = js['nodes']
    names = [n.get('name', '') for n in nodes]
    world = {}
    identity = [[1.0 if i == j else 0.0 for j in range(4)] for i in range(4)]

    def walk(idx, parent):
        m = mat_mul(parent, trs_matrix(nodes[idx]))
        world.setdefault(names[idx], m)
        for child in nodes[idx].get('children', []):
            walk(child, m)

    for root in js['scenes'][js.get('scene', 0)]['nodes']:
        walk(root, identity)
    return names, world


def world_pos(world, name):
    m = world[name]
    return [m[0][3], m[1][3], m[2][3]]


def normalized(v):
    n = math.sqrt(sum(x * x for x in v)) or 1.0
    return [x / n for x in v]


def bone_dir(world, a, b):
    pa, pb = world_pos(world, a), world_pos(world, b)
    return normalized([pb[i] - pa[i] for i in range(3)])


def rot_part(world, name):
    """取世界矩阵的旋转部分并正交化（去掉缩放）。"""
    m = world[name]
    cols = [[m[0][j], m[1][j], m[2][j]] for j in range(3)]
    x = normalized(cols[0])
    dot = sum(x[i] * cols[1][i] for i in range(3))
    y = normalized([cols[1][i] - dot * x[i] for i in range(3)])
    z = [x[1] * y[2] - x[2] * y[1], x[2] * y[0] - x[0] * y[2], x[0] * y[1] - x[1] * y[0]]
    return [[x[0], y[0], z[0]], [x[1], y[1], z[1]], [x[2], y[2], z[2]]]


def mesh_world_center(js, node_index, world):
    """网格包围盒中心的世界坐标（几何在顶点数据里，节点通常不带平移）。"""
    node = js['nodes'][node_index]
    mn = [1e9, 1e9, 1e9]
    mx = [-1e9, -1e9, -1e9]
    for prim in js['meshes'][node['mesh']]['primitives']:
        acc = js['accessors'][prim['attributes']['POSITION']]
        for i in range(3):
            mn[i] = min(mn[i], acc['min'][i])
            mx[i] = max(mx[i], acc['max'][i])
    local = [(mn[i] + mx[i]) * 0.5 for i in range(3)]
    m = world[node.get('name', '')]
    return [m[i][0] * local[0] + m[i][1] * local[1] + m[i][2] * local[2] + m[i][3] for i in range(3)]


# ------------------------------------------------------------------------ glb

def parse_glb(data):
    magic, version, length = struct.unpack('<III', data[:12])
    if magic != 0x46546C67:
        raise SystemExit('不是 GLB 文件')
    if version != 2:
        raise SystemExit('仅支持 glTF 2.0 二进制，收到版本 %d' % version)
    if length != len(data):
        raise SystemExit('GLB 头部长度 %d 与文件大小 %d 不一致' % (length, len(data)))
    off = 12
    js, bin_chunk = None, b''
    while off < len(data):
        chunk_len, chunk_type = struct.unpack('<II', data[off:off + 8])
        chunk = data[off + 8:off + 8 + chunk_len]
        if chunk_type == 0x4E4F534A:
            js = json.loads(chunk.decode('utf-8'))
        elif chunk_type == 0x004E4942:
            bin_chunk = chunk
        off += 8 + chunk_len
    if js is None:
        raise SystemExit('GLB 缺少 JSON chunk')
    return js, bin_chunk


def build_glb(js, bin_chunk):
    js_bytes = json.dumps(js, ensure_ascii=False, separators=(',', ':')).encode('utf-8')
    js_pad = (-len(js_bytes)) % 4
    js_bytes += b' ' * js_pad
    bin_pad = (-len(bin_chunk)) % 4
    bin_bytes = bin_chunk + b'\x00' * bin_pad
    total = 12 + 8 + len(js_bytes) + 8 + len(bin_bytes)
    out = struct.pack('<III', 0x46546C67, 2, total)
    out += struct.pack('<II', len(js_bytes), 0x4E4F534A) + js_bytes
    out += struct.pack('<II', len(bin_bytes), 0x004E4942) + bin_bytes
    return out


# ----------------------------------------------------------------------- main

ARM_TARGETS = {
    'UpperArmL': (-1.0, 0.0, 0.0),
    'UpperArmR': (1.0, 0.0, 0.0),
}


def find_node_index(js, candidates):
    for i, node in enumerate(js['nodes']):
        if node.get('name') in candidates:
            return i
    raise SystemExit('找不到节点：%s' % '/'.join(candidates))


def normalize(src_path, dst_path, arm_names, face_like, hair_like):
    js, bin_chunk = parse_glb(open(src_path, 'rb').read())
    orig_json = json.dumps(js, sort_keys=True)

    # ---- A. 根节点 180° 偏航：+Z 朝向翻到 -Z ----
    roots = js['scenes'][js.get('scene', 0)]['nodes']
    yaw = qaxis((0.0, 1.0, 0.0), 180.0)
    rotations_before = {}
    for idx in roots:
        node = js['nodes'][idx]
        q = tuple(node.get('rotation', [0.0, 0.0, 0.0, 1.0]))
        rotations_before[idx] = q
        node['rotation'] = list(qnorm(qmul(yaw, q)))

    # ---- B. 上臂 A-pose -> T-pose ----
    names, world = world_transforms(js)
    arm_report = []
    for side in ('L', 'R'):
        upper_names, lower_names = arm_names[side]
        upper = find_node_index(js, upper_names)
        lower = find_node_index(js, lower_names)
        upper_name = js['nodes'][upper]['name']
        lower_name = js['nodes'][lower]['name']
        current = bone_dir(world, upper_name, lower_name)
        target = ARM_TARGETS['UpperArm' + side]
        world_rot = rot_part(world, upper_name)
        q_world = mat3_q(world_rot)
        delta_world = qshortest_arc(current, target)
        # Δ_local = W⁻¹ · Δ_world · W
        delta_local = qnorm(qmul(qmul(qconj(q_world), delta_world), q_world))
        rest = tuple(js['nodes'][upper].get('rotation', [0.0, 0.0, 0.0, 1.0]))
        js['nodes'][upper]['rotation'] = list(qnorm(qmul(rest, delta_local)))
        arm_report.append((side, upper_name, current, target))

    names, world = world_transforms(js)

    # ---- 断言 ----
    problems = []
    for side in ('L', 'R'):
        upper_names, lower_names = arm_names[side]
        upper = find_node_index(js, upper_names)
        lower = find_node_index(js, lower_names)
        got = bone_dir(world, js['nodes'][upper]['name'], js['nodes'][lower]['name'])
        want = ARM_TARGETS['UpperArm' + side]
        err = max(abs(got[i] - want[i]) for i in range(3))
        if err > 0.02:
            problems.append('%s 上臂方向偏差 %.3f（%s vs %s）' % (side, err, got, want))

    face_pos = None
    hair_pos = None
    for i, node in enumerate(js['nodes']):
        name = node.get('name', '')
        if 'mesh' not in node:
            continue
        if face_pos is None and any(face_pos_k in name for face_pos_k in face_like):
            face_pos = i
        if hair_pos is None and any(k in name for k in hair_like):
            hair_pos = i
    if face_pos is not None and hair_pos is not None:
        fz = mesh_world_center(js, face_pos, world)[2]
        hz = mesh_world_center(js, hair_pos, world)[2]
        if not fz < hz:
            problems.append('朝向未翻转：Face z=%.3f 未小于 Hair z=%.3f' % (fz, hz))
    else:
        problems.append('未能同时定位 Face/Hair 网格节点，无法校验朝向')

    min_y = 1e9
    max_y = -1e9
    for node in js['nodes']:
        if 'mesh' not in node:
            continue
        for prim in js['meshes'][node['mesh']]['primitives']:
            acc = js['accessors'][prim['attributes']['POSITION']]
            min_y = min(min_y, acc['min'][1])
            max_y = max(max_y, acc['max'][1])
    height = max_y - min_y
    if abs(min_y) > 0.01:
        problems.append('脚底不在 y=0：min_y=%.4f' % min_y)

    if problems:
        for p in problems:
            print('[FAIL] ' + p)
        raise SystemExit(2)

    # ---- 报告 ----
    print('输入 : %s' % src_path)
    print('输出 : %s' % dst_path)
    print('高度 : %.4f m（脚底 min_y=%.4f）' % (height, min_y))
    for side, name, before, target in arm_report:
        print('%s 上臂 %-16s %s -> %s' % (side, name, [round(v, 3) for v in before], list(target)))
    for i, node in enumerate(js['nodes']):
        if 'mesh' in node and node.get('name') in ('Face', 'Hair_Back'):
            print('%-10s 世界包围盒中心 z=%.4f' % (node['name'], mesh_world_center(js, i, world)[2]))

    data = build_glb(js, bin_chunk)
    with open(dst_path, 'wb') as f:
        f.write(data)
    print('写出 : %d 字节（原 %d）' % (len(data), len(open(src_path, 'rb').read())))
    if json.dumps(js, sort_keys=True) == orig_json:
        print('[WARN] JSON 未发生变化，输入可能已是归一化模型')


if __name__ == '__main__':
    if len(sys.argv) != 3:
        print(__doc__)
        raise SystemExit(64)
    normalize(
        sys.argv[1],
        sys.argv[2],
        arm_names={
            'L': (('LeftUpperArm', 'J_Bip_L_UpperArm'), ('LeftLowerArm', 'J_Bip_L_LowerArm')),
            'R': (('RightUpperArm', 'J_Bip_R_UpperArm'), ('RightLowerArm', 'J_Bip_R_LowerArm')),
        },
        face_like=('Face',),
        hair_like=('Hair_Back',),
    )
