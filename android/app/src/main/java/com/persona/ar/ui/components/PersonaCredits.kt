package com.persona.ar.ui.components

/**
 * 角色模型署名条目：对应 assets/models 目录下 persona.json 文件中的 id/name/author/version。
 * 纯数据结构，不依赖 Android，便于 JVM 单测。
 */
data class PersonaCredit(
    val id: String,
    val name: String,
    val author: String,
    val version: String
)

private fun extractJsonStringField(json: String, field: String): String? {
    val pattern = Regex("\"" + Regex.escape(field) + "\"\\s*:\\s*\"((?:[^\"\\\\]|\\\\.)*)\"")
    val raw = pattern.find(json)?.groupValues?.getOrNull(1) ?: return null
    return unescapeJsonString(raw)
}

private fun unescapeJsonString(raw: String): String {
    if (!raw.contains('\\')) return raw
    val out = StringBuilder(raw.length)
    var i = 0
    while (i < raw.length) {
        val c = raw[i]
        if (c == '\\' && i + 1 < raw.length) {
            when (val next = raw[i + 1]) {
                '"' -> { out.append('"'); i += 2 }
                '\\' -> { out.append('\\'); i += 2 }
                '/' -> { out.append('/'); i += 2 }
                'n' -> { out.append('\n'); i += 2 }
                't' -> { out.append('\t'); i += 2 }
                'r' -> { out.append('\r'); i += 2 }
                'b' -> { out.append('\b'); i += 2 }
                'f' -> { out.append('\u000C'); i += 2 }
                'u' -> {
                    val hex = raw.substring(i + 2, minOf(i + 6, raw.length))
                    val code = hex.toIntOrNull(16)
                    if (code != null && hex.length == 4) out.append(code.toChar()) else out.append(next)
                    i += 2 + hex.length
                }
                else -> { out.append(next); i += 2 }
            }
        } else {
            out.append(c); i += 1
        }
    }
    return out.toString()
}

/**
 * 从单个 *.persona.json 文本解析署名条目（纯函数，不依赖 Android/JSON 库）。
 * id、name 为必填，缺失或空白时返回 null；author、version 缺失时为空字符串。
 */
fun parsePersonaCredit(json: String): PersonaCredit? {
    val id = extractJsonStringField(json, "id")?.trim().orEmpty()
    val name = extractJsonStringField(json, "name")?.trim().orEmpty()
    if (id.isEmpty() || name.isEmpty()) return null
    return PersonaCredit(
        id = id,
        name = name,
        author = extractJsonStringField(json, "author")?.trim().orEmpty(),
        version = extractJsonStringField(json, "version")?.trim().orEmpty()
    )
}
