package systems.pkt.lingon.terminal

import kotlin.math.max
import systems.pkt.lingon.protocol.ScrollbackRow

fun buildScrollbackSnapshot(
    live: TerminalSnapshot,
    scrollback: List<ScrollbackRow>,
    offset: Int,
): TerminalSnapshot {
    if (offset <= 0 || scrollback.isEmpty()) {
        return live
    }
    val cols = live.cols
    val rows = live.rows
    if (cols <= 0 || rows <= 0) {
        return live
    }
    val totalRows = scrollback.size + rows
    val maxOffset = max(0, totalRows - rows)
    val clampedOffset = offset.coerceIn(0, maxOffset)
    if (clampedOffset == 0) {
        return live
    }
    var start = totalRows - rows - clampedOffset
    if (start < 0) {
        start = 0
    }

    val displayRows = rows + clampedOffset
    val size = cols * displayRows
    val runes = IntArray(size)
    val modes = IntArray(size)
    val fg = IntArray(size)
    val bg = IntArray(size)
    var graphemes: Array<String>? = null
    val hyperlinks = if (live.hyperlinks != null || scrollback.any { it.hyperlinksCount > 0 }) {
        Array(size) { "" }
    } else null
    fun copyGrapheme(index: Int, text: String) {
        if (text.isEmpty()) return
        val cells = graphemes ?: Array(size) { "" }.also { graphemes = it }
        cells[index] = text
    }

    fun fillFromRow(dstRow: Int, row: ScrollbackRow) {
        val base = dstRow * cols
        val rowRunes = row.runesList
        val rowModes = row.modesList
        val rowFg = row.fgList
        val rowBg = row.bgList
        val rowGraphemes = row.graphemesList
        for (x in 0 until cols) {
            val idx = base + x
            hyperlinks?.set(idx, row.hyperlinksList.getOrElse(x) { "" })
            if (x < rowRunes.size) runes[idx] = rowRunes[x]
            if (x < rowModes.size) modes[idx] = rowModes[x]
            if (x < rowFg.size) fg[idx] = rowFg[x]
            if (x < rowBg.size) bg[idx] = rowBg[x]
            if (x < rowGraphemes.size) copyGrapheme(idx, rowGraphemes[x])
        }
    }

    for (viewRow in 0 until displayRows) {
        val sourceRow = start + viewRow
        if (sourceRow < scrollback.size) {
            fillFromRow(viewRow, scrollback[sourceRow])
            continue
        }
        val liveRow = sourceRow - scrollback.size
        if (liveRow < 0 || liveRow >= rows) {
            continue
        }
        val srcBase = liveRow * cols
        val dstBase = viewRow * cols
        for (x in 0 until cols) {
            val src = srcBase + x
            val dst = dstBase + x
            hyperlinks?.set(dst, live.hyperlinks?.getOrNull(src).orEmpty())
            if (src < live.runes.size) runes[dst] = live.runes[src]
            if (src < live.modes.size) modes[dst] = live.modes[src]
            if (src < live.fg.size) fg[dst] = live.fg[src]
            if (src < live.bg.size) bg[dst] = live.bg[src]
            live.graphemes?.getOrNull(src)?.let { copyGrapheme(dst, it) }
        }
    }

    return TerminalSnapshot(
        cols = cols,
        rows = displayRows,
        runes = runes,
        modes = modes,
        fg = fg,
        bg = bg,
        graphemes = graphemes,
        hyperlinks = hyperlinks,
        cursorX = 0,
        cursorY = 0,
        cursorVisible = false,
        mode = live.mode,
        title = live.title,
    )
}
