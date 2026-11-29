package systems.pkt.lingon.terminal

import android.content.Context
import android.graphics.Canvas
import android.graphics.Rect
import android.graphics.RectF
import androidx.core.content.res.use
import kotlin.math.abs
import kotlin.math.roundToInt

internal enum class SelectionHandle { Start, End }

internal class TerminalSelectionHandles(context: Context) {
    private val drawables = context.obtainStyledAttributes(
        intArrayOf(android.R.attr.textSelectHandleLeft, android.R.attr.textSelectHandleRight),
    ).use { attrs -> SelectionHandle.entries.associateWith { attrs.getDrawable(it.ordinal)?.mutate() } }

    data class Handle(val edge: SelectionHandle, val bounds: Rect, val aboveCell: Boolean) {
        fun hits(x: Float, y: Float, slop: Int): Boolean =
            y >= bounds.top && y <= bounds.bottom &&
                x >= bounds.left - slop && x <= bounds.right + slop
    }

    fun layout(edge: SelectionHandle, cell: RectF, viewportWidth: Int, viewportHeight: Int): Handle? {
        if (viewportWidth <= 0 || viewportHeight <= 0 ||
            cell.right <= 0f || cell.left >= viewportWidth || cell.bottom <= 0f || cell.top >= viewportHeight) {
            return null
        }
        val drawable = drawables[edge] ?: return null
        val width = drawable.intrinsicWidth.coerceIn(1, viewportWidth)
        val height = drawable.intrinsicHeight.coerceIn(1, viewportHeight)
        val x = if (edge == SelectionHandle.Start) cell.left - width * .75f else cell.right - width * .25f
        val left = x.roundToInt().coerceIn(0, viewportWidth - width)
        val above = cell.bottom + height > viewportHeight && cell.top >= height
        val y = if (above) cell.top - height else cell.bottom
        val top = y.roundToInt().coerceIn(0, viewportHeight - height)
        return Handle(edge, Rect(left, top, left + width, top + height), above)
    }

    fun separate(start: Handle, end: Handle, viewportWidth: Int) {
        if (!Rect.intersects(start.bounds, end.bounds)) return
        val space = start.bounds.right - end.bounds.left
        val shiftRight = space.coerceAtMost(viewportWidth - end.bounds.right)
        end.bounds.offset(shiftRight, 0)
        start.bounds.offset(-(space - shiftRight).coerceAtMost(start.bounds.left), 0)
    }

    fun hit(handles: List<Handle>, x: Float, y: Float, slop: Int): SelectionHandle? =
        handles.filter { it.hits(x, y, slop) }.minByOrNull { abs(x - it.bounds.exactCenterX()) }?.edge

    fun draw(canvas: Canvas, handle: Handle) {
        val drawable = drawables[handle.edge] ?: return
        drawable.bounds = handle.bounds
        val checkpoint = canvas.save()
        if (handle.aboveCell) {
            canvas.scale(1f, -1f, handle.bounds.exactCenterX(), handle.bounds.exactCenterY())
        }
        drawable.draw(canvas)
        canvas.restoreToCount(checkpoint)
    }
}
