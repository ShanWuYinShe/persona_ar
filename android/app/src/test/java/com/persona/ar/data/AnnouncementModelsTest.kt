package com.persona.ar.data

import com.google.gson.Gson
import com.persona.ar.data.model.Announcement
import com.persona.ar.data.model.AnnouncementPolicy
import com.persona.ar.data.model.AnnouncementsResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class AnnouncementModelsTest {
    @Test
    fun parsesAnnouncementsWithOptionalTimes() {
        val resp = Gson().fromJson(
            """{"announcements":[{"id":"ann_1","title":"维护","body":"今晚升级","starts_at":null,"ends_at":"2026-12-20T00:00:00+08:00","created_at":"2026-12-16T18:00:00+08:00","created_by":"ops"}]}""",
            AnnouncementsResponse::class.java
        )
        assertEquals(1, resp.announcements.size)
        assertEquals("ann_1", resp.announcements[0].id)
        assertEquals("维护", resp.announcements[0].title)
        assertEquals("今晚升级", resp.announcements[0].body)
        assertEquals("2026-12-20T00:00:00+08:00", resp.announcements[0].endsAt)
        // 旧服务端无此接口/空响应不崩溃
        assertNull(AnnouncementPolicy.nextVisible(emptyList(), emptySet()))
    }

    @Test
    fun nextVisiblePicksFirstNonDismissedWithId() {
        val a = Announcement(id = "a", title = "A", body = "x")
        val b = Announcement(id = "b", title = "B", body = "y")
        val blank = Announcement(id = " ", title = "B", body = "z")
        val list = listOf(blank, a, b)
        assertEquals("a", AnnouncementPolicy.nextVisible(list, emptySet())?.id)
        assertEquals("b", AnnouncementPolicy.nextVisible(list, setOf("a"))?.id)
        assertNull(AnnouncementPolicy.nextVisible(list, setOf("a", "b")))
    }
}