package com.persona.ar.ui.components

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import com.persona.ar.data.model.PayErrorMapper
import com.persona.ar.data.model.PayPhase
import com.persona.ar.data.model.PayProvider
import com.persona.ar.data.model.PayProviderPolicy
import com.persona.ar.data.model.formatPayAmountFen

/**
 * 充值对话框：金额预设 + 支付渠道选择，下单后跳外部支付并等待结果。 
 * 渠道可见性与 mock 文案走 [PayProviderPolicy]，与 ViewModel 的过滤保持同一口径。
 */
@Composable
fun PayDialog(
    phase: PayPhase,
    providers: List<PayProvider>,
    presetsFen: List<Long>,
    selectedAmountFen: Long,
    selectedProviderId: String,
    isDebug: Boolean,
    payUrlToOpen: String? = null,
    message: String? = null,
    onDismiss: () -> Unit,
    onSelectAmount: (Long) -> Unit,
    onSelectProvider: (String) -> Unit,
    onCreateOrder: () -> Unit,
    onRetry: () -> Unit,
    onCheckNow: () -> Unit,
    onPayUrlConsumed: () -> Unit
) {
    val context = LocalContext.current
    var openError by remember { mutableStateOf<String?>(null) }
    val borderColor = Color(0xFF281C38)

    LaunchedEffect(payUrlToOpen) {
        val url = payUrlToOpen?.trim().orEmpty()
        if (url.isNotEmpty()) {
            try {
                context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
            } catch (e: Exception) {
                openError = "无法打开支付页面，请稍后重试"
            }
            onPayUrlConsumed()
        }
    }

    Dialog(onDismissRequest = onDismiss) {
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(24.dp))
                .background(Color(0xFFFFFDF9))
                .border(2.dp, borderColor, RoundedCornerShape(24.dp))
                .padding(20.dp)
        ) {
            Column(modifier = Modifier.fillMaxWidth().verticalScroll(rememberScrollState())) {
                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                    Text(text = "充值", color = borderColor, fontSize = 17.sp, fontWeight = FontWeight.Black, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    IconButton(onClick = onDismiss) {
                        Icon(imageVector = Icons.Filled.Close, contentDescription = "关闭充值", tint = borderColor, modifier = Modifier.size(20.dp))
                    }
                }
                Spacer(modifier = Modifier.height(4.dp))

                when (phase) {
                    PayPhase.LOADING -> {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            CircularProgressIndicator(modifier = Modifier.size(20.dp), color = Color(0xFFFF5277))
                            Spacer(modifier = Modifier.size(10.dp))
                            Text(text = "加载支付渠道中...", fontSize = 12.sp, color = Color(0xFF6B587B))
                        }
                    }
                    PayPhase.WAITING -> {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            CircularProgressIndicator(modifier = Modifier.size(20.dp), color = Color(0xFFFF5277))
                            Spacer(modifier = Modifier.size(10.dp))
                            Text(text = "等待支付中...", fontSize = 14.sp, fontWeight = FontWeight.Bold, color = borderColor, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        Spacer(modifier = Modifier.height(8.dp))
                        Text(
                            text = "已打开支付页面，请在浏览器/微信/支付宝中完成支付后返回；返回时将自动确认结果。当前金额 " + formatPayAmountFen(selectedAmountFen) + "。",
                            fontSize = 11.sp,
                            color = Color(0xFF6B587B),
                            lineHeight = 15.sp
                        )
                        openError?.let { Spacer(modifier = Modifier.height(6.dp)); Text(text = it, fontSize = 11.sp, color = Color(0xFFC62828), lineHeight = 14.sp) }
                        Spacer(modifier = Modifier.height(12.dp))
                        Button(onClick = onCheckNow, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), colors = ButtonDefaults.buttonColors(containerColor = Color(0xFFFF5277))) {
                            Text(text = "我已完成支付，立即确认", fontSize = 13.sp, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        Spacer(modifier = Modifier.height(8.dp))
                        Button(onClick = onDismiss, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), colors = ButtonDefaults.buttonColors(containerColor = Color.White, contentColor = borderColor)) {
                            Text(text = "稍后确认", fontSize = 13.sp, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                    }
                    PayPhase.SUCCEEDED -> {
                        Text(text = message ?: "充值成功", fontSize = 14.sp, fontWeight = FontWeight.Bold, color = Color(0xFF2E7D32), lineHeight = 18.sp)
                        Spacer(modifier = Modifier.height(12.dp))
                        Button(onClick = onDismiss, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), colors = ButtonDefaults.buttonColors(containerColor = Color(0xFF00C853))) {
                            Text(text = "知道了", fontSize = 13.sp, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                    }
                    else -> {
                        Text(text = "充值金额", fontSize = 12.sp, fontWeight = FontWeight.Bold, color = borderColor, maxLines = 1)
                        Spacer(modifier = Modifier.height(6.dp))
                        presetsFen.chunked(4).forEach { rowPresets ->
                            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                rowPresets.forEach { preset ->
                                    GameMiniChip(
                                        title = formatPayAmountFen(preset),
                                        isSelected = preset == selectedAmountFen,
                                        activeColor = Color(0xFFFF5277),
                                        onClick = { onSelectAmount(preset) },
                                        modifier = Modifier.weight(1f).heightIn(min = 48.dp)
                                    )
                                }
                                repeat(4 - rowPresets.size) { Spacer(modifier = Modifier.weight(1f)) }
                            }
                            Spacer(modifier = Modifier.height(6.dp))
                        }

                        Spacer(modifier = Modifier.height(6.dp))
                        Text(text = "支付渠道", fontSize = 12.sp, fontWeight = FontWeight.Bold, color = borderColor, maxLines = 1)
                        Spacer(modifier = Modifier.height(6.dp))
                        if (providers.isEmpty()) {
                            Text(text = PayErrorMapper.PROVIDER_UNAVAILABLE_MESSAGE, fontSize = 11.sp, color = Color(0xFFC62828), lineHeight = 14.sp)
                        } else {
                            providers.chunked(2).forEach { rowProviders ->
                                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                    rowProviders.forEach { provider ->
                                        GameMiniChip(
                                            title = PayProviderPolicy.displayLabel(provider, isDebug),
                                            isSelected = provider.id == selectedProviderId,
                                            activeColor = Color(0xFF00B0FF),
                                            onClick = { onSelectProvider(provider.id) },
                                            modifier = Modifier.weight(1f).heightIn(min = 48.dp)
                                        )
                                    }
                                    repeat(2 - rowProviders.size) { Spacer(modifier = Modifier.weight(1f)) }
                                }
                                Spacer(modifier = Modifier.height(6.dp))
                            }
                        }

                        val visibleMessage = openError ?: message
                        if (!visibleMessage.isNullOrBlank()) {
                            Spacer(modifier = Modifier.height(4.dp))
                            Text(text = visibleMessage, fontSize = 11.sp, color = Color(0xFFC62828), lineHeight = 14.sp)
                        }
                        Spacer(modifier = Modifier.height(10.dp))
                        if (phase == PayPhase.FAILED) {
                            Button(onClick = onRetry, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp), colors = ButtonDefaults.buttonColors(containerColor = Color(0xFFFF5277))) {
                                Text(text = "重新下单", fontSize = 13.sp, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        } else {
                            val creating = phase == PayPhase.CREATING
                            Button(
                                onClick = onCreateOrder,
                                enabled = !creating && providers.isNotEmpty(),
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                                colors = ButtonDefaults.buttonColors(containerColor = Color(0xFFFF5277))
                            ) {
                                Text(text = if (creating) "下单中..." else "立即充值 " + formatPayAmountFen(selectedAmountFen), fontSize = 13.sp, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                        Spacer(modifier = Modifier.height(8.dp))
                        Text(text = "支付将在外部浏览器/微信/支付宝中完成，返回后自动确认。", fontSize = 10.sp, color = Color(0xFF6B587B), lineHeight = 13.sp)
                    }
                }
            }
        }
    }
}
