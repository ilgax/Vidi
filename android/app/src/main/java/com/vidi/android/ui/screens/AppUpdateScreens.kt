package com.vidi.android.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import com.vidi.android.R
import com.vidi.android.ui.theme.LocalVidiPalette
import com.vidi.android.ui.theme.Reveal
import com.vidi.android.ui.theme.VidiCard
import com.vidi.android.ui.theme.VidiMark

@Composable
fun AppUpdateRequiredScreen(
    onRetry: () -> Unit,
    onOpenPlayStore: () -> Unit,
    onLater: (() -> Unit)? = null,
) {
    val palette = LocalVidiPalette.current
    Surface(
        modifier = Modifier.fillMaxSize(),
        color = palette.canvas,
    ) {
        Column(
            modifier = Modifier
                .fillMaxSize()
                .padding(horizontal = 24.dp, vertical = 32.dp),
            verticalArrangement = Arrangement.Center,
        ) {
            Reveal {
                Column {
                    VidiMark(size = 56.dp)
                    Spacer(modifier = Modifier.height(24.dp))
                    Text(
                        text = stringResource(R.string.update_required_title),
                        style = MaterialTheme.typography.displaySmall,
                    )
                    Spacer(modifier = Modifier.height(10.dp))
                    Text(
                        text = stringResource(R.string.update_required_message),
                        style = MaterialTheme.typography.bodyLarge,
                        color = palette.muted,
                    )
                }
            }
            Spacer(modifier = Modifier.height(28.dp))
            Reveal(120) {
                Column {
                    Button(onClick = onOpenPlayStore, modifier = Modifier.fillMaxWidth().height(56.dp)) {
                        Text(stringResource(R.string.update_required_open_play), style = MaterialTheme.typography.titleMedium)
                    }
                    Spacer(modifier = Modifier.height(10.dp))
                    OutlinedButton(onClick = onRetry, modifier = Modifier.fillMaxWidth().height(56.dp)) {
                        Text(stringResource(R.string.update_required_retry), style = MaterialTheme.typography.titleMedium)
                    }
                    if (onLater != null) {
                        Spacer(modifier = Modifier.height(10.dp))
                        TextButton(onClick = onLater, modifier = Modifier.fillMaxWidth().height(48.dp)) {
                            Text(stringResource(R.string.update_required_later), style = MaterialTheme.typography.titleMedium)
                        }
                    }
                }
            }
        }
    }
}

@Composable
fun FlexibleUpdatePromptDialog(
    onLater: () -> Unit,
    onUpdate: () -> Unit,
) {
    AlertDialog(
        onDismissRequest = onLater,
        title = {
            Text(
                text = stringResource(R.string.update_available_title),
                style = MaterialTheme.typography.headlineSmall,
            )
        },
        text = {
            Text(
                text = stringResource(R.string.update_available_message),
                style = MaterialTheme.typography.bodyMedium,
            )
        },
        confirmButton = {
            Button(onClick = onUpdate) {
                Text(stringResource(R.string.update_available_update))
            }
        },
        dismissButton = {
            TextButton(onClick = onLater) {
                Text(stringResource(R.string.update_available_later))
            }
        },
        containerColor = LocalVidiPalette.current.surface,
    )
}

@Composable
fun FlexibleUpdateReadyBanner(onComplete: () -> Unit) {
    VidiCard(
        modifier = Modifier
            .fillMaxWidth()
            .padding(12.dp),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(start = 20.dp, end = 12.dp, top = 12.dp, bottom = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = stringResource(R.string.update_ready_title),
                modifier = Modifier.weight(1f),
                style = MaterialTheme.typography.titleMedium,
            )
            Spacer(modifier = Modifier.width(12.dp))
            Button(onClick = onComplete) {
                Text(stringResource(R.string.update_ready_action))
            }
        }
    }
}
