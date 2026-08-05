package com.vidi.android.ui

internal object DevPortalPatternPolicy {
    const val POINT_COUNT = 16
    const val MIN_POINTS = 5
    const val MAX_POINTS = 64

    fun appendPoint(path: List<Int>, point: Int): List<Int> {
        if (point !in 0 until POINT_COUNT || path.lastOrNull() == point) {
            return path
        }
        if (path.size >= MAX_POINTS) {
            return path
        }
        return path + point
    }

    fun isValid(path: List<Int>): Boolean =
        path.size in MIN_POINTS..MAX_POINTS &&
            path.all { it in 0 until POINT_COUNT } &&
            path.zipWithNext().none { (from, to) -> from == to }

    fun serialize(path: List<Int>): String = path.joinToString("-")
}
