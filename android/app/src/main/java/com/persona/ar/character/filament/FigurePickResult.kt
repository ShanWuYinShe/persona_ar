package com.persona.ar.character.filament

import com.persona.ar.data.model.TouchPart

/**
 * GPU 拾取结果：把「本地手办部位触摸」与「远端替身 3D 本体点击」分流到不同交互链路。
 *
 * 本地手办命中时返回具体身体部位，继续走原有的摸头/牵手反应；
 * 远端替身命中时返回共享空间里的替身 id（与名牌点击的 onAvatarTap 同一 id），用于弹出互动面板；
 * 其余情况统一返回 [Miss]，保持原有「点击空白不触发任何交互动作」的行为。
 */
sealed interface FigurePickResult {
    /** 命中本地手办身体部位，交由原有 TouchPart 互动逻辑处理。 */
    data class LocalPart(val part: TouchPart) : FigurePickResult

    /** 命中远端替身 3D 本体，携带其共享空间 id。 */
    data class RemoteAvatar(val remoteId: String) : FigurePickResult

    /** 未命中（空白、地面、已隐藏的远端实体等），不改变原有放置/拖拽行为。 */
    data object Miss : FigurePickResult
}
