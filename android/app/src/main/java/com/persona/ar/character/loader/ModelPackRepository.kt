package com.persona.ar.character.loader

import android.content.Context
import android.util.Log
import com.persona.ar.data.model.PersonaModelManifest
import com.persona.ar.data.model.PersonaCatalogParser
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

/**
 * 运行时模型包管理：下载、校验、落盘与删除。
 *
 * 目录约定：`filesDir/models/<id>/figure.glb`；下载中的临时文件为 `figure.glb.tmp`。
 * 下载完成后才会原子重命名，因此「最终文件存在」即代表可用。
 * 弱网加固：专用超时客户端 + 网络类失败自动重试（指数退避）+ 临时文件断点续传；
 * 校验失败（大小/SHA 不符）不重试且删除临时文件，最终仍须通过完整校验才会落盘。
 */
class ModelPackRepository(
    private val context: Context,
    private val client: OkHttpClient = defaultDownloadClient()
) {

    companion object {
        private const val ROOT_DIR = "models"
        private const val FILE_NAME = "figure.glb"
        private const val TMP_NAME = "figure.glb.tmp"
        private const val CATALOG_DIR = "model_pack"
        private const val CATALOG_FILE = "catalog.json"

        /** 远端角色目录（新增角色不需要发版 App） */
        const val CATALOG_URL =
            "https://github.com/ShanWuYinShe/persona_ar/releases/download/models-v2/catalog.json"

        /**
         * GitHub 资源在国内网络经常连不上（真机复现：catalog 与模型下载均为
         * `SocketTimeoutException: failed to connect to github.com:443`）。
         * 下载地址按顺序回退：直连 → 镜像。镜像只是同一文件的加速入口，
         * 落盘前的文件大小与 SHA-256 校验不变，完整性不受镜像影响。
         */
        private val GITHUB_MIRROR_PREFIXES = listOf(
            "https://ghproxy.net/",
            "https://gh-proxy.com/"
        )

        /** 生成同一文件的候选下载地址（非 GitHub 地址原样返回）。 */
        fun candidateUrls(url: String): List<String> =
            if (!url.contains("://github.com/") && !url.contains("://www.github.com/")) {
                listOf(url)
            } else {
                (listOf(url) + GITHUB_MIRROR_PREFIXES.map { it + url }).distinct()
            }

        /**
         * 模型下载专用 OkHttpClient：connect 15s / read 30s / call 90s。
         * call 超时只限制单次尝试时长，超时未完成的部分留在临时文件里由上层重试续传接管，
         * 因此弱网下不需要无限拉长单次调用，而是靠「多次尝试 + 续传」把文件拼完整。
         */
        fun defaultDownloadClient(): OkHttpClient = OkHttpClient.Builder()
            .connectTimeout(15, TimeUnit.SECONDS)
            .readTimeout(30, TimeUnit.SECONDS)
            .callTimeout(90, TimeUnit.SECONDS)
            .build()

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

    /**
     * 拉取远端角色目录；失败时回退到上次成功缓存，二者都不可用返回 null。
     */
    suspend fun fetchCatalog(): List<PersonaModelManifest>? = withContext(Dispatchers.IO) {
        val cacheDir = File(context.filesDir, CATALOG_DIR).apply { mkdirs() }
        val cacheFile = File(cacheDir, CATALOG_FILE)
        runCatching {
            var lastError: Throwable? = null
            for (candidate in candidateUrls(CATALOG_URL)) {
                try {
                    val request = Request.Builder().url(candidate).build()
                    client.newCall(request).execute().use { response ->
                        if (!response.isSuccessful) error("HTTP ${response.code}")
                        val body = response.body?.string().orEmpty()
                        val catalog = PersonaCatalogParser.parse(body) ?: error("目录解析失败")
                        runCatching { cacheFile.writeText(body) }
                        return@runCatching catalog.models
                    }
                } catch (e: Exception) {
                    lastError = e
                    Log.w("ModelPack", "目录候选失败，尝试下一个地址：$candidate", e)
                }
            }
            throw lastError ?: IllegalStateException("目录拉取失败")
        }.getOrElse {
            Log.w("ModelPack", "远端角色目录拉取失败，尝试缓存", it)
            runCatching {
                if (!cacheFile.isFile) null
                else PersonaCatalogParser.parse(cacheFile.readText())?.models
            }.getOrNull()
        }
    }

    /**
     * 下载并校验模型文件（弱网下自动重试 + 断点续传）。
     *
     * - 网络类失败（[IOException]）按 [DownloadRetryPolicy] 指数退避重试最多 3 次，
     *   重试期间已报告的进度保持不变（进度单调不回退），最终失败信息带已重试次数；
     * - 校验失败（大小/SHA 不符、HTTP 非成功状态）不重试；
     * - 上次遗留的临时文件若服务器支持 Range 则续传，服务器返回 200 时从头开始；
     *   无论是否续传，最终文件都会按期望大小与 SHA-256 完整校验后才原子落盘。
     */
    suspend fun download(
        manifest: PersonaModelManifest,
        onProgress: (Float) -> Unit = {}
    ): Result<Unit> = withContext(Dispatchers.IO) {
        val url = manifest.remoteUrl?.takeIf { it.isNotBlank() }
            ?: return@withContext Result.failure(IllegalStateException("该角色没有配置下载地址"))
        val dir = File(File(context.filesDir, ROOT_DIR), manifest.id)
        if (!dir.exists() && !dir.mkdirs()) {
            return@withContext Result.failure(IllegalStateException("无法创建模型目录"))
        }
        val target = File(dir, FILE_NAME)
        if (target.isFile && target.length() > 0L) {
            onProgress(1f)
            return@withContext Result.success(Unit)
        }
        // 进度单调不回退：重试、以及服务器忽略 Range 从头下载时，都不得把已展示的进度打回 0
        var maxProgress = 0f
        fun emitProgress(progress: Float) {
            val value = progress.coerceIn(0f, 1f)
            if (value > maxProgress) {
                maxProgress = value
                onProgress(value)
            }
        }
        // 直连失败后依次换镜像重试：同一个文件、同一套大小/SHA 校验。
        val candidates = candidateUrls(url)
        var failedAttempts = 0
        var lastError: Throwable = IllegalStateException("下载失败")
        while (true) {
            try {
                downloadOnce(manifest, candidates[failedAttempts % candidates.size], dir, ::emitProgress)
                return@withContext Result.success(Unit)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                failedAttempts++
                lastError = e
                if (!DownloadRetryPolicy.shouldRetry(e, failedAttempts)) break
                val delayMs = DownloadRetryPolicy.backoffDelayMs(failedAttempts)
                Log.w("ModelPack", "下载失败（id=${manifest.id}，第 $failedAttempts 次尝试），${delayMs}ms 后重试", e)
                delay(delayMs)
            }
        }
        val error = lastError
        Log.w("ModelPack", "下载最终失败 id=${manifest.id} url=$url", error)
        val retriesDone = (failedAttempts - 1).coerceAtLeast(0)
        Result.failure(Exception(DownloadRetryPolicy.describeFailure(error, retriesDone), error))
    }

    /**
     * 单次下载尝试（含断点续传）。失败时抛异常，交给上层决定是否重试：
     * - 网络类 [IOException]（含读取超时/断连）：临时文件保留部分下载内容，供下次续传；
     * - [DownloadValidationException]（HTTP 非成功、大小/SHA 不符、空文件等）：临时文件已删除，不重试。
     */
    private fun downloadOnce(
        manifest: PersonaModelManifest,
        url: String,
        dir: File,
        onProgress: (Float) -> Unit
    ) {
        val target = File(dir, FILE_NAME)
        val tmp = File(dir, TMP_NAME)
        // 续传起点：上次遗留临时文件已下载的字节数；若已达/超过期望总大小，
        // 则残留只可能是完整或损坏文件，直接从头下载比续传（可能触发 HTTP 416）更稳妥
        var resumeBytes = if (tmp.isFile) tmp.length() else 0L
        if (resumeBytes > 0L && manifest.remoteBytes > 0L && resumeBytes >= manifest.remoteBytes) {
            tmp.delete()
            resumeBytes = 0L
        }
        val requestBuilder = Request.Builder().url(url)
        ModelPackVerifier.rangeHeaderFor(resumeBytes)?.let { requestBuilder.header("Range", it) }
        client.newCall(requestBuilder.build()).execute().use { response ->
            if (response.code == 416 && resumeBytes > 0L) {
                // 服务器判定续传起点无效：清掉临时文件并以 IOException 触发从头重下（计入正常重试）
                tmp.delete()
                throw IOException("续传起点无效（HTTP 416），将从头重新下载")
            }
            if (!response.isSuccessful) {
                throw DownloadValidationException("下载失败：HTTP ${response.code}")
            }
            if (resumeBytes > 0L) {
                Log.i("ModelPack", "断点续传 id=${manifest.id}，已下载 $resumeBytes 字节，服务器响应 HTTP ${response.code}")
            }
            // 206 且确有续传前缀才追加；其余情况（200 忽略 Range、首次下载）从头写入并截断临时文件
            val append = response.code == 206 && resumeBytes > 0L
            val startBytes = if (append) resumeBytes else 0L
            val body = response.body ?: throw DownloadValidationException("下载失败：响应为空")
            val declared = body.contentLength()
            val expectedBytes = when {
                manifest.remoteBytes > 0L -> manifest.remoteBytes
                declared > 0L -> startBytes + declared
                else -> 0L
            }
            val digest = MessageDigest.getInstance("SHA-256")
            if (append) {
                // 把续传前缀回填进 digest，使最终 SHA 校验覆盖整文件而非仅本次新增部分
                tmp.inputStream().use { input ->
                    val buffer = ByteArray(64 * 1024)
                    while (true) {
                        val read = input.read(buffer)
                        if (read <= 0) break
                        digest.update(buffer, 0, read)
                    }
                }
            }
            if (expectedBytes > 0L && startBytes > 0L) {
                onProgress((startBytes.toFloat() / expectedBytes).coerceIn(0f, 1f))
            }
            var received = startBytes
            body.byteStream().use { input ->
                FileOutputStream(tmp, append).use { output ->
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
                throw DownloadValidationException("下载失败：文件为空")
            }
            if (!ModelPackVerifier.sizeMatches(received, expectedBytes)) {
                tmp.delete()
                throw DownloadValidationException(ModelPackVerifier.describeSizeMismatch(received, expectedBytes))
            }
            val actualHex = ModelPackVerifier.sha256Hex(digest)
            val expectedHex = manifest.remoteSha256
            if (!ModelPackVerifier.hashMatches(actualHex, expectedHex)) {
                tmp.delete()
                throw DownloadValidationException(ModelPackVerifier.describeHashMismatch(actualHex, expectedHex.orEmpty()))
            }
            if (target.exists()) target.delete()
            if (!tmp.renameTo(target)) {
                tmp.delete()
                throw DownloadValidationException("下载失败：写入最终文件失败")
            }
            onProgress(1f)
        }
    }

    fun remove(id: String): Boolean {
        val dir = File(File(context.filesDir, ROOT_DIR), id)
        if (!dir.exists()) return true
        return dir.deleteRecursively()
    }
}
