package com.persona.ar.character.loader

import android.content.Context
import android.util.Log
import com.persona.ar.data.model.PersonaModelManifest
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.File
import java.security.MessageDigest

/**
 * 运行时模型包管理：下载、校验、落盘与删除。
 *
 * 目录约定：`filesDir/models/<id>/figure.glb`；下载中的临时文件为 `figure.glb.tmp`。
 * 下载完成后才会原子重命名，因此「最终文件存在」即代表可用。
 */
class ModelPackRepository(
    private val context: Context,
    private val client: OkHttpClient = OkHttpClient()
) {

    companion object {
        private const val ROOT_DIR = "models"
        private const val FILE_NAME = "figure.glb"
        private const val TMP_NAME = "figure.glb.tmp"

        fun modelFile(context: Context, id: String): File =
            File(File(context.filesDir, ROOT_DIR), "$id/$FILE_NAME")
    }

    fun isInstalled(id: String): Boolean {
        val file = modelFile(context, id)
        return file.isFile && file.length() > 0L
    }

    fun installedIds(): Set<String> {
        val root = File(context.filesDir, ROOT_DIR)
        val dirs = root.listFiles() ?: return emptySet()
        return dirs.filter { it.isDirectory && File(it, FILE_NAME).let { f -> f.isFile && f.length() > 0L } }
            .map { it.name }
            .toSet()
    }

    suspend fun download(
        manifest: PersonaModelManifest,
        onProgress: (Float) -> Unit = {}
    ): Result<Unit> = withContext(Dispatchers.IO) {
        runCatching {
            val url = manifest.remoteUrl?.takeIf { it.isNotBlank() }
                ?: error("该角色没有配置下载地址")
            val dir = File(File(context.filesDir, ROOT_DIR), manifest.id)
            if (!dir.exists() && !dir.mkdirs()) error("无法创建模型目录")
            val target = File(dir, FILE_NAME)
            if (target.isFile && target.length() > 0L) {
                onProgress(1f)
                return@runCatching
            }
            val tmp = File(dir, TMP_NAME)
            if (tmp.exists()) tmp.delete()

            val request = Request.Builder().url(url).build()
            client.newCall(request).execute().use { response ->
                if (!response.isSuccessful) error("下载失败：HTTP ${response.code}")
                val body = response.body ?: error("下载失败：响应为空")
                val declared = body.contentLength()
                val expectedBytes = when {
                    manifest.remoteBytes > 0L -> manifest.remoteBytes
                    declared > 0L -> declared
                    else -> 0L
                }
                val digest = MessageDigest.getInstance("SHA-256")
                var received = 0L
                body.byteStream().use { input ->
                    tmp.outputStream().use { output ->
                        val buffer = ByteArray(64 * 1024)
                        while (true) {
                            val read = input.read(buffer)
                            if (read <= 0) break
                            output.write(buffer, 0, read)
                            digest.update(buffer, 0, read)
                            received += read
                            if (expectedBytes > 0L) {
                                onProgress((received.toFloat() / expectedBytes).coerceIn(0f, 1f))
                            }
                        }
                    }
                }
                if (received <= 0L) {
                    tmp.delete()
                    error("下载失败：文件为空")
                }
                if (!ModelPackVerifier.sizeMatches(received, expectedBytes)) {
                    tmp.delete()
                    error(ModelPackVerifier.describeSizeMismatch(received, expectedBytes))
                }
                val actualHex = ModelPackVerifier.sha256Hex(digest)
                val expectedHex = manifest.remoteSha256
                if (!ModelPackVerifier.hashMatches(actualHex, expectedHex)) {
                    tmp.delete()
                    error(ModelPackVerifier.describeHashMismatch(actualHex, expectedHex.orEmpty()))
                }
                if (target.exists()) target.delete()
                if (!tmp.renameTo(target)) {
                    tmp.delete()
                    error("下载失败：写入最终文件失败")
                }
                onProgress(1f)
            }
        }.onFailure { error ->
            Log.w("ModelPack", "下载失败 id=${manifest.id} url=${manifest.remoteUrl}", error)
        }
    }

    fun remove(id: String): Boolean {
        val dir = File(File(context.filesDir, ROOT_DIR), id)
        if (!dir.exists()) return true
        return dir.deleteRecursively()
    }
}
