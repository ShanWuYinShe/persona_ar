package com.persona.ar.ar

import android.content.Context
import android.graphics.SurfaceTexture
import android.opengl.GLES11Ext
import android.opengl.GLES20
import android.opengl.GLSurfaceView
import android.os.Handler
import android.os.Looper
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalLifecycleOwner
import androidx.compose.ui.viewinterop.AndroidView
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.nio.FloatBuffer
import javax.microedition.khronos.egl.EGLConfig
import javax.microedition.khronos.opengles.GL10

/**
 * 华为 AR Engine 相机预览层。
 *
 * 相机纹理由 AR Engine 写入 external OES texture，再以全屏四边形绘制；
 * Filament 视图作为透明覆盖层叠加在其上。非华为设备不要调用该 Composable。
 */
@Composable
fun HuaweiAREngineCameraView(
    modifier: Modifier = Modifier,
    onSessionReady: (HuaweiAREngineSession) -> Unit = {},
    onSessionDisposed: () -> Unit = {}
) {
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val session = remember(context) { HuaweiAREngineSession(context) }
    val renderer = remember(session) { HuaweiAREngineRenderer(session) }
    val glViewState = remember { mutableStateOf<GLSurfaceView?>(null) }

    AndroidView(
        factory = { ctx ->
            android.util.Log.i("HuaweiAREngine", "camera view factory")
            onSessionReady(session)
            android.util.Log.i("HuaweiAREngine", "session start=${session.start()}")
            GLSurfaceView(ctx).apply {
                setZOrderMediaOverlay(true)
                setEGLContextClientVersion(2)
                preserveEGLContextOnPause = true
                setRenderer(renderer)
                renderMode = GLSurfaceView.RENDERMODE_CONTINUOUSLY
                renderer.hostView = this
                glViewState.value = this
            }
        },
        modifier = modifier
    )

    DisposableEffect(lifecycleOwner, session) {
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_RESUME -> {
                    glViewState.value?.onResume()
                    session.onResume()
                }
                Lifecycle.Event.ON_PAUSE -> {
                    glViewState.value?.onPause()
                    session.onPause()
                }
                else -> Unit
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose {
            lifecycleOwner.lifecycle.removeObserver(observer)
            session.onDestroy()
            onSessionDisposed()
        }
    }
}

private class HuaweiAREngineRenderer(
    private val session: HuaweiAREngineSession
) : GLSurfaceView.Renderer {
    private var surfaceTexture: SurfaceTexture? = null
    private var cameraTextureId = 0
    private var program = 0
    private var aPosition = 0
    private var aUv = 0
    private var uTexture = 0
    var hostView: GLSurfaceView? = null
    private var width = 1
    private var height = 1
    private var cameraTextureAttached = false
    private val mainHandler = Handler(Looper.getMainLooper())
    private val quad = floatArrayOf(-1f, -1f, 1f, -1f, -1f, 1f, 1f, 1f)
    private val uvs = floatArrayOf(0f, 0f, 1f, 0f, 0f, 1f, 1f, 1f)
    private val positionBuffer = ByteBuffer.allocateDirect(quad.size * 4).order(ByteOrder.nativeOrder()).asFloatBuffer().put(quad).position(0)
    private val uvInput: FloatBuffer = ByteBuffer.allocateDirect(uvs.size * 4).order(ByteOrder.nativeOrder()).asFloatBuffer().apply { put(uvs); position(0) }
    private val uvOutput: FloatBuffer = ByteBuffer.allocateDirect(uvs.size * 4).order(ByteOrder.nativeOrder()).asFloatBuffer().apply { put(uvs); position(0) }

    override fun onSurfaceCreated(gl: GL10?, config: EGLConfig?) {
        android.util.Log.i("HuaweiAREngine", "surface created")
        val textureId = IntArray(1)
        GLES20.glGenTextures(1, textureId, 0)
        cameraTextureId = textureId[0]
        GLES20.glBindTexture(GLES11Ext.GL_TEXTURE_EXTERNAL_OES, cameraTextureId)
        GLES20.glTexParameteri(GLES11Ext.GL_TEXTURE_EXTERNAL_OES, GLES20.GL_TEXTURE_MIN_FILTER, GLES20.GL_LINEAR)
        GLES20.glTexParameteri(GLES11Ext.GL_TEXTURE_EXTERNAL_OES, GLES20.GL_TEXTURE_MAG_FILTER, GLES20.GL_LINEAR)
        surfaceTexture = SurfaceTexture(cameraTextureId)
        // GL 上下文重建后纹理会换新名字，必须让 onSurfaceChanged 重新绑定给 AR Engine。
        cameraTextureAttached = false

        // transformDisplayUvCoords 输出的 u 方向与 GL 采样相反：
        // 只需水平翻转 u（v 保持不变），即得到正常竖屏方向；不要翻 v，否则上下颠倒。
        val vs = """attribute vec4 aPosition; attribute vec2 aUv; varying vec2 vUv; void main(){ gl_Position=aPosition; vUv=vec2(1.0-aUv.x, aUv.y); }"""
        val fs = """#extension GL_OES_EGL_image_external : require
precision mediump float; varying vec2 vUv; uniform samplerExternalOES uTexture; void main(){ gl_FragColor=texture2D(uTexture,vUv); }"""
        program = link(vs, fs)
        aPosition = GLES20.glGetAttribLocation(program, "aPosition")
        aUv = GLES20.glGetAttribLocation(program, "aUv")
        uTexture = GLES20.glGetUniformLocation(program, "uTexture")

    }

    override fun onSurfaceChanged(gl: GL10?, w: Int, h: Int) {
        android.util.Log.i("HuaweiAREngine", "surface changed ${w}x${h}")
        width = w.coerceAtLeast(1)
        height = h.coerceAtLeast(1)
        GLES20.glViewport(0, 0, w, h)
        // 每次 surface 变化都重新绑定：熄屏/回前台时 surface 可能重建但 GL 上下文仍保留，
        // 只在首次 attach 会漏掉 “已暂停但纹理已存在” 的恢复路径，导致回来一直黑屏。
        mainHandler.post {
            // App 固定竖屏：AR Engine display rotation 恒为 0，不跟随系统传感器旋转。
            cameraTextureAttached = session.attachCameraTexture(cameraTextureId, width, height, 0)
        }
    }

    override fun onDrawFrame(gl: GL10?) {
        val st = surfaceTexture ?: return
        val rotation = 0
        var frame: com.huawei.hiar.ARFrame? = null
        if (cameraTextureAttached) {
            frame = session.update(width, height, rotation, cameraTextureId)
            runCatching { st.updateTexImage() }
            frame?.let { f ->
                uvInput.position(0)
                uvOutput.position(0)
                runCatching { f.transformDisplayUvCoords(uvInput, uvOutput) }
            }
        }

        GLES20.glClearColor(0f, 0f, 0f, 1f)
        GLES20.glClear(GLES20.GL_COLOR_BUFFER_BIT)
        GLES20.glUseProgram(program)
        GLES20.glActiveTexture(GLES20.GL_TEXTURE0)
        GLES20.glBindTexture(GLES11Ext.GL_TEXTURE_EXTERNAL_OES, cameraTextureId)
        GLES20.glUniform1i(uTexture, 0)
        GLES20.glEnableVertexAttribArray(aPosition)
        GLES20.glVertexAttribPointer(aPosition, 2, GLES20.GL_FLOAT, false, 0, positionBuffer)
        GLES20.glEnableVertexAttribArray(aUv)
        uvOutput.position(0)
        GLES20.glVertexAttribPointer(aUv, 2, GLES20.GL_FLOAT, false, 0, uvOutput)
        GLES20.glDrawArrays(GLES20.GL_TRIANGLE_STRIP, 0, 4)
        GLES20.glDisableVertexAttribArray(aPosition)
        GLES20.glDisableVertexAttribArray(aUv)
    }

    private fun link(vs: String, fs: String): Int {
        val v = compile(GLES20.GL_VERTEX_SHADER, vs)
        val f = compile(GLES20.GL_FRAGMENT_SHADER, fs)
        return GLES20.glCreateProgram().also { p ->
            GLES20.glAttachShader(p, v)
            GLES20.glAttachShader(p, f)
            GLES20.glLinkProgram(p)
        }
    }

    private fun compile(type: Int, src: String): Int = GLES20.glCreateShader(type).also { s ->
        GLES20.glShaderSource(s, src)
        GLES20.glCompileShader(s)
    }
}
