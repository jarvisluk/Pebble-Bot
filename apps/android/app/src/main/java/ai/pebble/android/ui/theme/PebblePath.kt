package ai.pebble.android.ui.theme

import android.graphics.Path as AndroidPath
import androidx.compose.ui.graphics.Path

fun Path.setPebbleOutline(corners: List<DoubleArray>, k: Float) {
    reset()
    corners.forEachIndexed { i, c ->
        val ax = (c[0] * k).toFloat()
        val ay = (c[1] * k).toFloat()
        if (i == 0) moveTo(ax, ay) else lineTo(ax, ay)
        quadraticTo((c[2] * k).toFloat(), (c[3] * k).toFloat(), (c[4] * k).toFloat(), (c[5] * k).toFloat())
    }
    close()
}

fun AndroidPath.setPebbleOutline(corners: List<DoubleArray>, k: Float) {
    reset()
    corners.forEachIndexed { i, c ->
        val ax = (c[0] * k).toFloat()
        val ay = (c[1] * k).toFloat()
        if (i == 0) moveTo(ax, ay) else lineTo(ax, ay)
        quadTo((c[2] * k).toFloat(), (c[3] * k).toFloat(), (c[4] * k).toFloat(), (c[5] * k).toFloat())
    }
    close()
}
