package com.persona.ar.data.model

import com.google.gson.annotations.SerializedName

/** 运营公告（GET /api/v1/announcements 的 announcements 项）。 */
data class Announcement(
    val id: String = "",
    val title: String = "",
    val body: String = "",
    @SerializedName("starts_at") val startsAt: String? = null,
    @SerializedName("ends_at") val endsAt: String? = null,
    @SerializedName("created_at") val createdAt: String = ""
)

/** GET /api/v1/announcements 响应。 */
data class AnnouncementsResponse(
    val announcements: List<Announcement> = emptyList()
)

/** 公告展示策略（纯函数，可 JVM 单测）：按服务端顺序取第一条未被本次会话关闭的公告。 */
object AnnouncementPolicy {
    fun nextVisible(list: List<Announcement>, dismissedIds: Set<String>): Announcement? =
        list.firstOrNull { it.id.isNotBlank() && it.id !in dismissedIds }
}