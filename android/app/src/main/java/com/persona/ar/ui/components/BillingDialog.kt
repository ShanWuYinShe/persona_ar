package com.persona.ar.ui.components

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import com.persona.ar.data.model.BillingLedgerPolicy
import com.persona.ar.data.model.LedgerEntry
import com.persona.ar.data.model.formatBalanceFen

/**
 * 账单（本人余额流水）对话框：类型中文名、带符号金额（收入绿/支出红）、时间、备注。
 * 展示口径统一走 [BillingLedgerPolicy]，翻页与状态由 ViewModel 持有。 
 */
@Composable
fun BillingDialog(
    entries: List<LedgerEntry>,
    hasMore: Boolean,
    isLoading: Boolean,
    isLoadingMore: Boolean,
    errorMessage: String? = null,
    onDismiss: () -> Unit,
    onLoadMore: () -> Unit,
    onRetry: () -> Unit
) {
    val borderColor = Color(0xFF281C38)
    val surfaceCream = Color(0xFFFFFDF9)

    Dialog(onDismissRequest = onDismiss) {
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .fillMaxHeight(0.85f)
                .clip(RoundedCornerShape(24.dp))
                .background(surfaceCream)
                .border(2.dp, borderColor, RoundedCornerShape(24.dp))
                .padding(20.dp)
        ) {
            Column(modifier = Modifier.fillMaxWidth()) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text(
                        text = "账单",
                        color = borderColor,
                        fontSize = 17.sp,
                        fontWeight = FontWeight.Black
                    )
                    IconButton(
                        onClick = onDismiss,
                        modifier = Modifier.size(44.dp)
                    ) {
                        Box(
                            modifier = Modifier
                                .size(34.dp)
                                .clip(CircleShape)
                                .background(Color(0xFFFFE0E8))
                                .border(1.5.dp, borderColor, CircleShape),
                            contentAlignment = Alignment.Center
                        ) {
                            Icon(
                                imageVector = Icons.Default.Close,
                                contentDescription = "关闭账单",
                                tint = Color(0xFFFF5277),
                                modifier = Modifier.size(18.dp)
                            )
                        }
                    }
                }
                Spacer(modifier = Modifier.height(4.dp))

                when {
                    isLoading && entries.isEmpty() -> {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            CircularProgressIndicator(modifier = Modifier.size(20.dp), color = Color(0xFFFF5277))
                            Spacer(modifier = Modifier.width(10.dp))
                            Text(text = "加载账单中...", fontSize = 12.sp, color = Color(0xFF6B587B))
                        }
                    }
                    errorMessage != null && entries.isEmpty() -> {
                        Text(
                            text = errorMessage,
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Bold,
                            color = Color(0xFFC62828),
                            lineHeight = 16.sp
                        )
                        Spacer(modifier = Modifier.height(10.dp))
                        GameMiniChip(
                            title = "重试",
                            isSelected = false,
                            activeColor = Color(0xFF00B0FF),
                            onClick = onRetry,
                            modifier = Modifier.fillMaxWidth()
                        )
                    }
                    entries.isEmpty() -> {
                        Text(
                            text = "暂无账单记录",
                            fontSize = 12.sp,
                            color = Color(0xFF6B587B)
                        )
                    }
                    else -> {
                        Column(
                            modifier = Modifier
                                .weight(1f, fill = false)
                                .fillMaxWidth()
                                .verticalScroll(rememberScrollState()),
                            verticalArrangement = Arrangement.spacedBy(10.dp)
                        ) {
                            entries.forEach { entry ->
                                BillingEntryRow(entry = entry, borderColor = borderColor)
                            }
                            if (errorMessage != null) {
                                Text(
                                    text = errorMessage,
                                    fontSize = 11.sp,
                                    fontWeight = FontWeight.Bold,
                                    color = Color(0xFFC62828),
                                    lineHeight = 14.sp
                                )
                            }
                            if (hasMore) {
                                GameMiniChip(
                                    title = if (isLoadingMore) "加载中..." else "加载更多",
                                    isSelected = false,
                                    activeColor = Color(0xFF00B0FF),
                                    onClick = { if (!isLoadingMore) onLoadMore() },
                                    modifier = Modifier.fillMaxWidth()
                                )
                            } else {
                                Text(
                                    text = "没有更多了",
                                    fontSize = 10.sp,
                                    color = Color(0xFF9E8EA8),
                                    modifier = Modifier.align(Alignment.CenterHorizontally)
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun BillingEntryRow(entry: LedgerEntry, borderColor: Color) {
    val income = BillingLedgerPolicy.isIncome(entry)
    val amountColor = if (income) Color(0xFF2E7D32) else Color(0xFFC62828)
    val noteText = entry.note.trim().ifBlank { entry.model.trim() }
    Column(modifier = Modifier.fillMaxWidth()) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = BillingLedgerPolicy.typeLabel(entry.type),
                    fontSize = 12.sp,
                    fontWeight = FontWeight.Bold,
                    color = borderColor,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
                val timeText = BillingLedgerPolicy.formatTime(entry.ts)
                if (timeText.isNotEmpty()) {
                    Text(text = timeText, fontSize = 10.sp, color = Color(0xFF9E8EA8))
                }
            }
            Spacer(modifier = Modifier.width(8.dp))
            Text(
                text = BillingLedgerPolicy.amountText(entry),
                fontSize = 13.sp,
                fontWeight = FontWeight.Black,
                color = amountColor,
                maxLines = 1
            )
        }
        if (noteText.isNotEmpty()) {
            Text(
                text = noteText,
                fontSize = 10.sp,
                color = Color(0xFF6B587B),
                lineHeight = 13.sp,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis
            )
        }
        Text(
            text = "余额后 " + formatBalanceFen(entry.balanceAfter),
            fontSize = 10.sp,
            color = Color(0xFF9E8EA8)
        )
        Spacer(modifier = Modifier.height(8.dp))
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .height(1.dp)
                .background(borderColor.copy(alpha = 0.12f))
        )
    }
}
