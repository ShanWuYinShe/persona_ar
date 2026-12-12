package com.persona.ar.character.animation

import com.google.gson.JsonObject
import com.persona.ar.character.loader.PersonaPaletteMath
import kotlin.math.max
import kotlin.math.min

/**
 * 从 GLB 自身数据计算模型高度（世界空间包围盒的 Y 向尺寸）。
 *
 * 为什么不直接用 Filament 的 boundingBox：部分 GLB 的形态目标（morph target）accessor
 * 带有损坏的 min/max（实测 Seed-san 达到 2e37），一旦被计入包围盒，按高度归一化就会把
 * 模型缩成几十像素。这里只读基础 POSITION accessor 的 min/max，并按节点世界变换求解，
 * 结果与渲染无关、可单测。
 */
object GltfBounds {

    /** 合法高度范围：小于 0.1m 视为数据异常，大于 10m 视为数据异常。 */
    private const val MIN_HEIGHT_METERS = 0.1f
    private const val MAX_HEIGHT_METERS = 10f

    /** @return 世界空间高度（米）；数据不可用时返回 0f，由调用方回退 */
    fun figureHeightMeters(glb: ByteArray): Float {
        val root = runCatching { PersonaPaletteMath.parseGlb(glb)?.root }.getOrNull() ?: return 0f
        return heightMeters(root)
    }

    fun heightMeters(root: JsonObject): Float {
        val nodes = root.getAsJsonArray("nodes") ?: return 0f
        val count = nodes.size()
        if (count == 0) return 0f
        val parent = IntArray(count) { -1 }
        for (i in 0 until count) {
            val children = nodes[i].asJsonObject.getAsJsonArray("children") ?: continue
            for (c in children) {
                val idx = runCatching { c.asInt }.getOrNull() ?: continue
                if (idx in 0 until count) parent[idx] = i
            }
        }
        val worldCache = HashMap<Int, FloatArray>()
        var minY = Float.MAX_VALUE
        var maxY = -Float.MAX_VALUE
        for (i in 0 until count) {
            val node = nodes[i].asJsonObject
            val meshIndex = runCatching { node.get("mesh")?.asInt }.getOrNull() ?: continue
            val world = worldMatrix(root, nodes, parent, worldCache, i) ?: continue
            val meshes = root.getAsJsonArray("meshes") ?: continue
            if (meshIndex !in 0 until meshes.size()) continue
            val primitives = meshes[meshIndex].asJsonObject.getAsJsonArray("primitives") ?: continue
            for (p in primitives) {
                val posIndex = runCatching {
                    p.asJsonObject.getAsJsonObject("attributes").get("POSITION").asInt
                }.getOrNull() ?: continue
                val accessor = runCatching {
                    root.getAsJsonArray("accessors")[posIndex].asJsonObject
                }.getOrNull() ?: continue
                val minArr = accessor.getAsJsonArray("min") ?: continue
                val maxArr = accessor.getAsJsonArray("max") ?: continue
                if (minArr.size() < 3 || maxArr.size() < 3) continue
                val xs = floatArrayOf(minArr[0].asFloat, maxArr[0].asFloat)
                val ys = floatArrayOf(minArr[1].asFloat, maxArr[1].asFloat)
                val zs = floatArrayOf(minArr[2].asFloat, maxArr[2].asFloat)
                for (x in xs) {
                    for (y in ys) {
                        for (z in zs) {
                            val wy = world[4] * x + world[5] * y + world[6] * z + world[7]
                            if (!wy.isFinite()) continue
                            minY = min(minY, wy)
                            maxY = max(maxY, wy)
                        }
                    }
                }
            }
        }
        if (minY == Float.MAX_VALUE || !maxY.isFinite()) return 0f
        val height = maxY - minY
        return if (height.isFinite() && height in MIN_HEIGHT_METERS..MAX_HEIGHT_METERS) height else 0f
    }

    /** 世界矩阵（列主序 4x4，仅需第 2 行求 Y），递归到根。 */
    private fun worldMatrix(
        root: JsonObject,
        nodes: com.google.gson.JsonArray,
        parent: IntArray,
        cache: HashMap<Int, FloatArray>,
        index: Int,
        depth: Int = 0
    ): FloatArray? {
        cache[index]?.let { return it }
        if (depth > nodes.size()) return null
        val local = localMatrix(nodes[index].asJsonObject)
        val p = parent[index]
        val world = if (p < 0) {
            local
        } else {
            val parentWorld = worldMatrix(root, nodes, parent, cache, p, depth + 1) ?: return null
            multiply(parentWorld, local)
        }
        cache[index] = world
        return world
    }

    private fun localMatrix(node: JsonObject): FloatArray {
        val m = node.getAsJsonArray("matrix")
        if (m != null && m.size() == 16) {
            // glTF matrix 为列主序；转成行主序便于求解
            val out = FloatArray(16)
            for (c in 0 until 4) for (r in 0 until 4) out[r * 4 + c] = m[c * 4 + r].asFloat
            return out
        }
        val t = node.getAsJsonArray("translation")
        val r = node.getAsJsonArray("rotation")
        val s = node.getAsJsonArray("scale")
        val tx = t?.get(0)?.asFloat ?: 0f
        val ty = t?.get(1)?.asFloat ?: 0f
        val tz = t?.get(2)?.asFloat ?: 0f
        val qx = r?.get(0)?.asFloat ?: 0f
        val qy = r?.get(1)?.asFloat ?: 0f
        val qz = r?.get(2)?.asFloat ?: 0f
        val qw = r?.get(3)?.asFloat ?: 1f
        val sx = s?.get(0)?.asFloat ?: 1f
        val sy = s?.get(1)?.asFloat ?: 1f
        val sz = s?.get(2)?.asFloat ?: 1f
        val rot = quatToMatrix(qx, qy, qz, qw)
        return floatArrayOf(
            rot[0] * sx, rot[1] * sy, rot[2] * sz, tx,
            rot[3] * sx, rot[4] * sy, rot[5] * sz, ty,
            rot[6] * sx, rot[7] * sy, rot[8] * sz, tz,
            0f, 0f, 0f, 1f
        )
    }

    private fun quatToMatrix(x: Float, y: Float, z: Float, w: Float): FloatArray = floatArrayOf(
        1 - 2 * (y * y + z * z), 2 * (x * y - z * w), 2 * (x * z + y * w),
        2 * (x * y + z * w), 1 - 2 * (x * x + z * z), 2 * (y * z - x * w),
        2 * (x * z - y * w), 2 * (y * z + x * w), 1 - 2 * (x * x + y * y)
    )

    private fun multiply(a: FloatArray, b: FloatArray): FloatArray {
        val out = FloatArray(16)
        for (row in 0 until 4) {
            for (col in 0 until 4) {
                var sum = 0f
                for (k in 0 until 4) sum += a[row * 4 + k] * b[k * 4 + col]
                out[row * 4 + col] = sum
            }
        }
        return out
    }
}
