#!/usr/bin/env python3
"""把 Blender 导出的手办 GLB 归一化成动作层可直接驱动的资产。

动作层（FigureAnimator / PoseSolver）把每根骨骼的欧拉角当作**模型空间**旋转使用：
`local = restR * R(angles)`。这要求资产满足三条硬约束（旧 VRoid 资产天然满足）：

1. 静置时每根骨骼的世界旋转是单位矩阵（欧拉角语义=模型空间轴）；
2. 模型面朝 -Z、脚底 y=0；
3. 手臂水平（T-pose），因为所有动作角度都按 T-pose 基准调过。

Blender 导出的骨骼默认「Y 轴沿骨」、模型面朝 +Z、手臂 A-pose，三条都不满足。
本脚本只改**节点 TRS 与 inverseBindMatrices**，不动顶点/morph/normal：

    A. 手臂子树绕肩关节旋转，使上臂水平（A→T）；
    B. 整体绕 Y 轴 180°（面朝 +Z → -Z），烘焙进位置而不放在根节点上
       —— 根节点偏航会同时旋转骨骼坐标系，让动作层「垂臂 +rz」变成「举臂」；
    C. 每根骨骼局部旋转写单位四元数，局部平移取「新世界位置 − 父新世界位置」；
    D. 逐关节重算 IBM：IBM' = JW'⁻¹ · Y · A · JW · IBM。

顶点不旋转的原因：蒙皮矩阵 = JW'·IBM' = Y·A·JW·IBM，顶点落点已被整体旋转，
morph 增量同理由蒙皮矩阵旋转；这样网格数据零改动，只在骨骼上做等价变换。
"""

import argparse
import json
import math
import struct
import sys

MAGIC_GLTF = 0x46546C67
CHUNK_JSON = 0x4E4F534A
CHUNK_BIN = 0x004E4942


def load_glb(path):
    data = open(path, 'rb').read()
    magic, version, total = struct.unpack('<III', data[:12])
    if magic != MAGIC_GLTF:
        raise SystemExit('不是 GLB：%s' % path)
    offset = 12
    doc = None
    bin_chunk = None
    while offset + 8 <= len(data):
        length, ctype = struct.unpack('<II', data[offset:offset + 8])
        chunk = data[offset + 8:offset + 8 + length]
        if ctype == CHUNK_JSON:
            doc = json.loads(chunk.decode('utf-8'))
        elif ctype == CHUNK_BIN:
            bin_chunk = bytearray(chunk)
        offset += 8 + length
    if doc is None or bin_chunk is None:
        raise SystemExit('GLB 缺少 JSON 或 BIN chunk')
    return doc, bin_chunk


def write_glb(doc, bin_chunk, path):
    js = json.dumps(doc, ensure_ascii=False, separators=(',', ':')).encode('utf-8')
    js += b' ' * ((4 - len(js) % 4) % 4)
    bn = bytes(bin_chunk)
    bn += b'\x00' * ((4 - len(bn) % 4) % 4)
    total = 12 + 8 + len(js) + 8 + len(bn)
    with open(path, 'wb') as f:
        f.write(struct.pack('<III', MAGIC_GLTF, 2, total))
        f.write(struct.pack('<II', len(js), CHUNK_JSON))
        f.write(js)
        f.write(struct.pack('<II', len(bn), CHUNK_BIN))
        f.write(bn)
    return total


# ---------- 4x4 矩阵（行主序 list-of-lists，与 glTF 列主序互转在节点读写处处理） ----------

def mat_identity():
    return [[1.0, 0.0, 0.0, 0.0], [0.0, 1.0, 0.0, 0.0],
            [0.0, 0.0, 1.0, 0.0], [0.0, 0.0, 0.0, 1.0]]


def mat_mul(a, b):
    return [[sum(a[i][k] * b[k][j] for k in range(4)) for j in range(4)] for i in range(4)]


def mat_from_trs(t, q, s):
    x, y, z, w = q
    xx, yy, zz = x * x, y * y, z * z
    xy, xz, yz = x * y, x * z, y * z
    wx, wy, wz = w * x, w * y, w * z
    m = mat_identity()
    m[0][0] = 1 - 2 * (yy + zz); m[0][1] = 2 * (xy - wz); m[0][2] = 2 * (xz + wy)
    m[1][0] = 2 * (xy + wz); m[1][1] = 1 - 2 * (xx + zz); m[1][2] = 2 * (yz - wx)
    m[2][0] = 2 * (xz - wy); m[2][1] = 2 * (yz + wx); m[2][2] = 1 - 2 * (xx + yy)
    for i in range(3):
        for j in range(3):
            m[i][j] *= s[j]
        m[i][3] = t[i]
    return m


def mat_axis_angle(axis, angle):
    x, y, z = axis
    n = math.sqrt(x * x + y * y + z * z) or 1.0
    x, y, z = x / n, y / n, z / n
    c, s = math.cos(angle), math.sin(angle)
    t = 1.0 - c
    m = mat_identity()
    m[0][0] = t * x * x + c;     m[0][1] = t * x * y - s * z; m[0][2] = t * x * z + s * y
    m[1][0] = t * x * y + s * z; m[1][1] = t * y * y + c;     m[1][2] = t * y * z - s * x
    m[2][0] = t * x * z - s * y; m[2][1] = t * y * z + s * x; m[2][2] = t * z * z + c
    return m


def mat_inverse(m):
    a = [row[:] + [1.0 if i == j else 0.0 for j in range(4)] for i, row in enumerate(m)]
    for col in range(4):
        pivot = max(range(col, 4), key=lambda r: abs(a[r][col]))
        if abs(a[pivot][col]) < 1e-12:
            raise SystemExit('矩阵不可逆（节点带零缩放？）')
        a[col], a[pivot] = a[pivot], a[col]
        pv = a[col][col]
        a[col] = [v / pv for v in a[col]]
        for r in range(4):
            if r != col and a[r][col] != 0.0:
                f = a[r][col]
                a[r] = [a[r][k] - f * a[col][k] for k in range(8)]
    return [row[4:] for row in a]


def mat_apply(m, p):
    return [m[0][0] * p[0] + m[0][1] * p[1] + m[0][2] * p[2] + m[0][3],
            m[1][0] * p[0] + m[1][1] * p[1] + m[1][2] * p[2] + m[1][3],
            m[2][0] * p[0] + m[2][1] * p[1] + m[2][2] * p[2] + m[2][3]]


def node_local_matrix(node):
    if 'matrix' in node:
        m = node['matrix']
        return [[m[0], m[4], m[8], m[12]], [m[1], m[5], m[9], m[13]],
                [m[2], m[6], m[10], m[14]], [m[3], m[7], m[11], m[15]]]
    return mat_from_trs(node.get('translation', [0.0, 0.0, 0.0]),
                        node.get('rotation', [0.0, 0.0, 0.0, 1.0]),
                        node.get('scale', [1.0, 1.0, 1.0]))


def norm(v):
    n = math.sqrt(sum(x * x for x in v))
    return [x / n for x in v] if n > 1e-12 else [0.0, 0.0, 0.0]


def cross(a, b):
    return [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]]


def dot(a, b):
    return sum(x * y for x, y in zip(a, b))


def find_node(nodes, name):
    for i, n in enumerate(nodes):
        if n.get('name') == name:
            return i
    raise SystemExit('缺少节点：%s' % name)


def main():
    ap = argparse.ArgumentParser(description='归一化手办 GLB：T-pose / 面朝 -Z / 骨骼坐标系与模型轴对齐')
    ap.add_argument('src')
    ap.add_argument('dst')
    args = ap.parse_args()

    doc, bin_chunk = load_glb(args.src)
    nodes = doc['nodes']
    children = {i: list(n.get('children', [])) for i, n in enumerate(nodes)}
    parent = {}
    for i, kids in children.items():
        for c in kids:
            parent[c] = i

    roots = [i for i in range(len(nodes)) if i not in parent]

    def world_matrices():
        world = {}
        stack = [(r, mat_identity()) for r in roots]
        while stack:
            i, pm = stack.pop()
            w = mat_mul(pm, node_local_matrix(nodes[i]))
            world[i] = w
            for c in children.get(i, []):
                stack.append((c, w))
        return world

    world = world_matrices()

    def position(i):
        m = world[i]
        return [m[0][3], m[1][3], m[2][3]]

    def subtree(root):
        out, stack = [], [root]
        while stack:
            i = stack.pop()
            out.append(i)
            stack.extend(children.get(i, []))
        return out

    # ---- A. 手臂 A-pose → T-pose：绕肩关节把整条手臂子树旋到水平 ----
    arm_delta = {}   # node -> 旋转矩阵（世界空间）
    arm_report = []
    # 注意：这里在「原始 +Z 朝向」空间里对齐，偏航后左臂自然指向 -X；
    # 目标向量写成偏航后的 -X/+X 会得到镜像结果（偏航会把 X 取反）。
    for side, up_name, low_name, target, target_after_yaw in (
            ('L', 'LeftUpperArm', 'LeftLowerArm', [1.0, 0.0, 0.0], [-1.0, 0.0, 0.0]),
            ('R', 'RightUpperArm', 'RightLowerArm', [-1.0, 0.0, 0.0], [1.0, 0.0, 0.0])):
        up = find_node(nodes, up_name)
        low = find_node(nodes, low_name)
        pivot = position(up)
        d = norm([position(low)[k] - pivot[k] for k in range(3)])
        axis = cross(d, target)
        angle = math.acos(max(-1.0, min(1.0, dot(d, target))))
        delta = mat_axis_angle(axis, angle) if math.sqrt(dot(axis, axis)) > 1e-9 else mat_identity()
        for i in subtree(up):
            arm_delta[i] = (delta, pivot)
        arm_report.append((side, d, target_after_yaw, math.degrees(angle)))

    # ---- B. 整体 180° 偏航（烘焙进位置，不放在根节点） ----
    yaw = mat_axis_angle([0.0, 1.0, 0.0], math.pi)

    def new_world_position(i):
        p = position(i)
        if i in arm_delta:
            delta, pivot = arm_delta[i]
            rel = [p[k] - pivot[k] for k in range(3)]
            p = [pivot[k] + delta[k][0] * rel[0] + delta[k][1] * rel[1] + delta[k][2] * rel[2]
                 for k in range(3)]
        return mat_apply(yaw, p)

    skin = doc['skins'][0]
    joints = skin.get('joints', [])
    joint_set = set(joints)

    # ---- C. 骨骼节点写单位旋转 + 由新世界位置推出的局部平移 ----
    new_pos = {i: new_world_position(i) for i in range(len(nodes))}
    touched = set()
    for i in range(len(nodes)):
        is_bone_like = ('mesh' not in nodes[i]) and (i in joint_set or i in children)
        if not is_bone_like:
            continue
        if 'mesh' in nodes[i]:
            continue
        p = new_pos[i]
        p_parent = new_pos[parent[i]] if i in parent else [0.0, 0.0, 0.0]
        nodes[i].pop('matrix', None)
        nodes[i]['translation'] = [p[k] - p_parent[k] for k in range(3)]
        nodes[i]['rotation'] = [0.0, 0.0, 0.0, 1.0]
        if 'scale' not in nodes[i]:
            nodes[i]['scale'] = [1.0, 1.0, 1.0]
        touched.add(i)

    # 根节点（Armature）不再承担偏航
    for r in roots:
        nodes[r].pop('matrix', None)
        nodes[r]['rotation'] = [0.0, 0.0, 0.0, 1.0]
        nodes[r]['translation'] = [0.0, 0.0, 0.0]

    # ---- D. 重算 inverseBindMatrices ----
    ibm_accessor = skin.get('inverseBindMatrices')
    if ibm_accessor is None:
        raise SystemExit('skin 缺少 inverseBindMatrices')
    acc = doc['accessors'][ibm_accessor]
    bv = doc['bufferViews'][acc['bufferView']]
    base = bv.get('byteOffset', 0) + acc.get('byteOffset', 0)
    stride = bv.get('byteStride', 64)
    if acc['componentType'] != 5126 or acc['type'] != 'MAT4':
        raise SystemExit('inverseBindMatrices 必须是 float MAT4')

    # 规范化后的世界矩阵：单位旋转 + 新位置（保留原缩放，全为 1 时等价）
    new_world = {}
    for i in range(len(nodes)):
        s = nodes[i].get('scale', [1.0, 1.0, 1.0])
        new_world[i] = mat_from_trs(new_pos[i], [0.0, 0.0, 0.0, 1.0], s)

    for j, node_index in enumerate(joints):
        off = base + j * stride
        vals = struct.unpack_from('<16f', bin_chunk, off)
        old_ibm = [[vals[0], vals[4], vals[8], vals[12]],
                   [vals[1], vals[5], vals[9], vals[13]],
                   [vals[2], vals[6], vals[10], vals[14]],
                   [vals[3], vals[7], vals[11], vals[15]]]
        if node_index in arm_delta:
            delta, pivot = arm_delta[node_index]
            # 绕 pivot 的世界旋转：T(pivot) · delta · T(-pivot)，必须左乘在世界矩阵之前
            pivot_rot = mat_identity()
            for r in range(3):
                for c in range(3):
                    pivot_rot[r][c] = delta[r][c]
            for r in range(3):
                pivot_rot[r][3] = pivot[r] - sum(delta[r][c] * pivot[c] for c in range(3))
            transform = mat_mul(mat_mul(yaw, pivot_rot), world[node_index])
        else:
            transform = mat_mul(yaw, world[node_index])
        new_ibm = mat_mul(mat_inverse(new_world[node_index]), mat_mul(transform, old_ibm))
        out = [new_ibm[0][0], new_ibm[1][0], new_ibm[2][0], new_ibm[3][0],
               new_ibm[0][1], new_ibm[1][1], new_ibm[2][1], new_ibm[3][1],
               new_ibm[0][2], new_ibm[1][2], new_ibm[2][2], new_ibm[3][2],
               new_ibm[0][3], new_ibm[1][3], new_ibm[2][3], new_ibm[3][3]]
        struct.pack_into('<16f', bin_chunk, off, *out)

    total = write_glb(doc, bin_chunk, args.dst)

    # ---- 校验：骨骼世界旋转应严格为单位矩阵，手臂应水平 ----
    doc2, _ = load_glb(args.dst)
    nodes2 = doc2['nodes']
    children2 = {i: list(n.get('children', [])) for i, n in enumerate(nodes2)}
    parent2 = {c: i for i, kids in children2.items() for c in kids}
    roots2 = [i for i in range(len(nodes2)) if i not in parent2]
    world2 = {}
    stack = [(r, mat_identity()) for r in roots2]
    while stack:
        i, pm = stack.pop()
        w = mat_mul(pm, node_local_matrix(nodes2[i]))
        world2[i] = w
        for c in children2.get(i, []):
            stack.append((c, w))
    max_rot_err = 0.0
    for i in joints:
        m = world2[i]
        for r in range(3):
            for c in range(3):
                expected = 1.0 if r == c else 0.0
                max_rot_err = max(max_rot_err, abs(m[r][c] - expected))
    if max_rot_err > 1e-3:
        raise SystemExit('骨骼静置世界旋转未对齐单位矩阵，最大误差 %.4f' % max_rot_err)

    def pos2(i):
        m = world2[i]
        return [m[0][3], m[1][3], m[2][3]]

    print('写出 %s（%d 字节）' % (args.dst, total))
    for side, d_old, target, angle in arm_report:
        low = 'LeftLowerArm' if side == 'L' else 'RightLowerArm'
        up = 'LeftUpperArm' if side == 'L' else 'RightUpperArm'
        a = pos2(find_node(nodes2, up))
        b = pos2(find_node(nodes2, low))
        nd = norm([b[k] - a[k] for k in range(3)])
        err = math.sqrt(sum((nd[k] - target[k]) ** 2 for k in range(3)))
        print('  %s 上臂 %s -> [%.3f,%.3f,%.3f]（旋转 %.1f°，误差 %.4f）'
              % (side, '[' + ','.join('%.3f' % v for v in d_old) + ']', nd[0], nd[1], nd[2], angle, err))
        if err > 0.02:
            raise SystemExit('%s 上臂未达到 T-pose，误差 %.4f' % (side, err))

    feet = [pos2(i) for i in joints]
    min_y = min(p[1] for p in feet)
    head = pos2(find_node(nodes2, 'Head'))
    print('  骨骼世界旋转与单位矩阵最大误差 %.6f' % max_rot_err)
    print('  最低骨骼 y=%.4f，头顶 y=%.4f' % (min_y, head[1]))
    if abs(min_y) > 0.05:
        raise SystemExit('脚底未落在 y=0（最低骨骼 y=%.4f）' % min_y)


if __name__ == '__main__':
    main()
