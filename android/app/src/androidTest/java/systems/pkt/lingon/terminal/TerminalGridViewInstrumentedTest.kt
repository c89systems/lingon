package systems.pkt.lingon.terminal

import android.graphics.Bitmap
import android.graphics.Canvas
import android.os.SystemClock
import android.view.MotionEvent
import android.view.View
import androidx.compose.ui.graphics.Color
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import systems.pkt.lingon.DefaultTerminalZoom

@RunWith(AndroidJUnit4::class)
class TerminalGridViewInstrumentedTest {
    @Test
    fun unicodeGlyphInkFitsTheHostCells() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        instrumentation.runOnMainSync {
            val failures = mutableListOf<String>()
            for ((text, span) in listOf("ⓘ" to 1, "☺" to 1, "☺️" to 1, "🙂" to 2, "❤️" to 2, "👩‍💻" to 2)) {
                val snapshot = TerminalSnapshot.fromProto(systems.pkt.lingon.protocol.Snapshot.newBuilder()
                    .setCols(span).setRows(1)
                    .addAllRunes(listOf(text.codePointAt(0)) + List(span - 1) { 0 })
                    .addAllGraphemes(listOf(text) + List(span - 1) { "" }).build())
                val view = TerminalGridView(instrumentation.targetContext).apply {
                    measure(exactlyMeasureSpec(320), exactlyMeasureSpec(140))
                    layout(0, 0, 320, 140)
                    update(snapshot = snapshot, fontSizeSp = 32, minFontSizeSp = 8,
                        palette = TerminalPalette(defaultFg = Color.White, defaultBg = Color.Black),
                        frameSeq = 1, hostCols = span, hostRows = 1, fitToViewWidth = false,
                        zoomFactor = DefaultTerminalZoom, panResetNonce = 0, scrollbackOffsetRows = 0,
                        imeVisible = false, isLoading = false)
                }
                val bitmap = Bitmap.createBitmap(view.width, view.height, Bitmap.Config.ARGB_8888)
                try {
                    view.draw(Canvas(bitmap))
                    val right = kotlin.math.ceil(view.getScaledCellWidthForTesting() * span).toInt()
                    val bottom = kotlin.math.ceil(view.getScaledCellHeightForTesting()).toInt()
                    var ink = 0
                    var overflow = 0
                    for (y in 0 until view.height) for (x in 0 until view.width) {
                        if (bitmap.getPixel(x, y) == android.graphics.Color.BLACK) continue
                        if (x < right && y < bottom) ink++ else overflow++
                    }
                    if (ink <= 20 || overflow != 0) {
                        failures.add("$text in $span cells has $ink visible pixels and $overflow overflowing pixels")
                    }
                } finally {
                    bitmap.recycle()
                }
            }
            assertTrue(failures.joinToString("\n"), failures.isEmpty())
        }
    }

    @Test
    fun wideEmojiRemainsVisibleWhenItsLeadingCellIsPannedOffscreen() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        instrumentation.runOnMainSync {
            val snapshot = terminalSnapshot(listOf(" \u0000"), 40)
            snapshot.runes[0] = 0x1f642
            val view = TerminalGridView(instrumentation.targetContext).apply {
                measure(exactlyMeasureSpec(240), exactlyMeasureSpec(140))
                layout(0, 0, 240, 140)
                update(snapshot = snapshot, fontSizeSp = 32, minFontSizeSp = 8,
                    palette = TerminalPalette(defaultFg = Color.White, defaultBg = Color.Black),
                    frameSeq = 1, hostCols = snapshot.cols, hostRows = 1, fitToViewWidth = false,
                    zoomFactor = DefaultTerminalZoom, panResetNonce = 0, scrollbackOffsetRows = 0,
                    imeVisible = false, isLoading = false)
            }
            val offset = kotlin.math.ceil(view.getScaledCellWidthForTesting())
            view.restoreViewportState(view.captureViewportState().copy(
                cameraOffsetXPx = offset, preferredCameraOffsetXPx = offset, mode = TerminalViewportMode.Manual,
            ))
            val bitmap = Bitmap.createBitmap(view.width, view.height, Bitmap.Config.ARGB_8888)
            try {
                view.draw(Canvas(bitmap))
                assertEquals(offset, view.getCameraOffsetXForTesting())
                val ink = (0 until bitmap.height).sumOf { y ->
                    (0 until offset.toInt()).count { x -> bitmap.getPixel(x, y) != android.graphics.Color.BLACK }
                }
                assertTrue("the visible half of 🙂 disappeared at the viewport edge", ink > 20)
            } finally {
                bitmap.recycle()
            }
        }
    }

    @Test
    fun wideRuneSelectionCopiesOriginalTextAndAnchorsContinuationTouches() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        instrumentation.runOnMainSync {
            val snapshot = terminalSnapshot(listOf("日\u0000本\u0000 \u0000\u0000 ok"), 10)
            snapshot.runes[5] = 0x1f642
            val originalBackground = android.graphics.Color.rgb(34, 68, 102)
            snapshot.bg.fill(COLOR_TRUE or 0x224466)
            val view = TerminalGridView(instrumentation.targetContext).apply {
                measure(exactlyMeasureSpec(720), exactlyMeasureSpec(240))
                layout(0, 0, 720, 240)
                update(snapshot = snapshot, fontSizeSp = 14, minFontSizeSp = 8,
                    palette = TerminalPalette(defaultFg = Color.White, defaultBg = Color.Black),
                    frameSeq = 1, hostCols = 10, hostRows = 1, fitToViewWidth = false,
                    zoomFactor = DefaultTerminalZoom, panResetNonce = 0, scrollbackOffsetRows = 0,
                    imeVisible = false, isLoading = false)
                setSelectionMode(true)
            }
            fun select(firstCol: Int, lastCol: Int) {
                val cellWidth = view.getScaledCellWidthForTesting()
                val y = view.getScaledCellHeightForTesting() * 0.5f
                val time = SystemClock.uptimeMillis()
                view.dispatchTouchEvent(MotionEvent.obtain(time, time, MotionEvent.ACTION_DOWN, cellWidth * (firstCol + 0.5f), y, 0))
                view.dispatchTouchEvent(MotionEvent.obtain(time, time + 16, MotionEvent.ACTION_MOVE, cellWidth * (lastCol + 0.5f), y, 0))
                view.dispatchTouchEvent(MotionEvent.obtain(time, time + 32, MotionEvent.ACTION_UP, cellWidth * (lastCol + 0.5f), y, 0))
            }
            fun assertHighlight(firstCol: Int, lastCol: Int) {
                val bitmap = Bitmap.createBitmap(view.width, view.height, Bitmap.Config.ARGB_8888)
                try {
                    view.draw(Canvas(bitmap))
                    val cellWidth = view.getScaledCellWidthForTesting()
                    for (col in 0 until snapshot.cols) {
                        val expected = if (col in firstCol..lastCol) android.graphics.Color.WHITE else originalBackground
                        assertEquals("selection $firstCol..$lastCol background at cell $col", expected,
                            bitmap.getPixel((cellWidth * col + 1f).toInt(), 1))
                    }
                } finally {
                    bitmap.recycle()
                }
            }
            select(0, 9)
            assertEquals("日本 🙂 ok", view.selectedText())
            assertHighlight(0, 9)
            select(3, 6)
            assertEquals("本 🙂", view.selectedText())
            assertHighlight(2, 6)
            select(6, 3)
            assertEquals("本 🙂", view.selectedText())
            assertHighlight(2, 6)
            for (col in 0..1) {
                select(col, col)
                assertEquals("日", view.selectedText())
                assertHighlight(0, 1)
            }
            for (col in 5..6) {
                select(col, col)
                assertEquals("🙂", view.selectedText())
                assertHighlight(5, 6)
            }
            select(9, 9)
            assertEquals("k", view.selectedText())
            assertHighlight(9, 9)
        }
    }

    @Test
    fun selectionDragCopiesCellsWithWhiteHighlightAndTwoFingerPanPreservesSelection() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        instrumentation.runOnMainSync {
            val view = TerminalGridView(instrumentation.targetContext).apply {
                measure(exactlyMeasureSpec(200), exactlyMeasureSpec(100))
                layout(0, 0, 200, 100)
                update(
                    snapshot = terminalSnapshot(rows = listOf("hello world".padEnd(40)), cols = 40),
                    fontSizeSp = 14,
                    minFontSizeSp = 8,
                    palette = TerminalPalette(defaultFg = Color.White, defaultBg = Color.Black),
                    frameSeq = 1,
                    hostCols = 40,
                    hostRows = 1,
                    fitToViewWidth = false,
                    zoomFactor = DefaultTerminalZoom,
                    panResetNonce = 0,
                    scrollbackOffsetRows = 0,
                    imeVisible = false,
                    isLoading = false,
                )
                setSelectionMode(true)
            }
            val cellWidth = view.getScaledCellWidthForTesting()
            val cellHeight = view.getScaledCellHeightForTesting()
            val downTime = SystemClock.uptimeMillis()
            view.dispatchTouchEvent(MotionEvent.obtain(downTime, downTime, MotionEvent.ACTION_DOWN, cellWidth * 1.5f, cellHeight * 0.5f, 0))
            view.dispatchTouchEvent(MotionEvent.obtain(downTime, downTime + 16, MotionEvent.ACTION_MOVE, cellWidth * 3.5f, cellHeight * 0.5f, 0))
            view.dispatchTouchEvent(MotionEvent.obtain(downTime, downTime + 32, MotionEvent.ACTION_UP, cellWidth * 3.5f, cellHeight * 0.5f, 0))
            assertEquals("ell", view.selectedText())

            val bitmap = Bitmap.createBitmap(200, 100, Bitmap.Config.ARGB_8888)
            view.draw(Canvas(bitmap))
            assertEquals(android.graphics.Color.WHITE, bitmap.getPixel((cellWidth * 2f + 1f).toInt(), 1))

            val initialCameraX = view.getCameraOffsetXForTesting()
            dispatchTwoFingerPan(view, 160f, 120f, 50f, downTime + 64)
            assertTrue(view.getCameraOffsetXForTesting() > initialCameraX)
            assertEquals("ell", view.selectedText())
        }
    }

    @Test
    fun httpsLinkTapOpensLinkWithoutFocusTapFallback() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        var openedUrl: String? = null
        var focused = false

        instrumentation.runOnMainSync {
            val view = TerminalGridView(instrumentation.targetContext).apply {
                setOnOpenLink { url ->
                    openedUrl = url
                    true
                }
                setOnTap {
                    focused = true
                }
                measure(exactlyMeasureSpec(720), exactlyMeasureSpec(240))
                layout(0, 0, 720, 240)
                update(
                    snapshot = terminalSnapshot(
                        rows = listOf("open https://example.test now"),
                        cols = 32,
                    ),
                    fontSizeSp = 14,
                    minFontSizeSp = 8,
                    palette = TerminalPalette(defaultFg = Color.White, defaultBg = Color.Black),
                    frameSeq = 1,
                    hostCols = 32,
                    hostRows = 1,
                    fitToViewWidth = false,
                    zoomFactor = DefaultTerminalZoom,
                    panResetNonce = 0,
                    scrollbackOffsetRows = 0,
                    imeVisible = false,
                    isLoading = false,
                )
            }

            assertEquals("https://example.test", view.getLinkAtCellForTesting(row = 0, col = 5))
            val cellWidth = view.getScaledCellWidthForTesting()
            val cellHeight = view.getScaledCellHeightForTesting()
            assertTrue("terminal cell width was not measured", cellWidth > 0f)
            assertTrue("terminal cell height was not measured", cellHeight > 0f)

            dispatchSinglePointerTap(view, x = cellWidth * 6.5f, y = cellHeight * 0.5f)

            assertEquals("https://example.test", openedUrl)
            assertFalse("link tap should not fall through to terminal focus", focused)
        }
    }

    @Test
    fun delimitedHttpsLinkTapOpensTrimmedLink() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        var openedUrl: String? = null

        instrumentation.runOnMainSync {
            val view = TerminalGridView(instrumentation.targetContext).apply {
                setOnOpenLink { url ->
                    openedUrl = url
                    true
                }
                measure(exactlyMeasureSpec(720), exactlyMeasureSpec(240))
                layout(0, 0, 720, 240)
                update(
                    snapshot = terminalSnapshot(
                        rows = listOf("open <https://example.test> now"),
                        cols = 33,
                    ),
                    fontSizeSp = 14,
                    minFontSizeSp = 8,
                    palette = TerminalPalette(defaultFg = Color.White, defaultBg = Color.Black),
                    frameSeq = 1,
                    hostCols = 33,
                    hostRows = 1,
                    fitToViewWidth = false,
                    zoomFactor = DefaultTerminalZoom,
                    panResetNonce = 0,
                    scrollbackOffsetRows = 0,
                    imeVisible = false,
                    isLoading = false,
                )
            }

            assertEquals("https://example.test", view.getLinkAtCellForTesting(row = 0, col = 6))
            assertEquals(null, view.getLinkAtCellForTesting(row = 0, col = 26))
            val cellWidth = view.getScaledCellWidthForTesting()
            val cellHeight = view.getScaledCellHeightForTesting()
            assertTrue("terminal cell width was not measured", cellWidth > 0f)
            assertTrue("terminal cell height was not measured", cellHeight > 0f)

            dispatchSinglePointerTap(view, x = cellWidth * 7.5f, y = cellHeight * 0.5f)

            assertEquals("https://example.test", openedUrl)
        }
    }

    @Test
    fun wideUnicodeLinkTapOnLastContinuationOpensFullUrl() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        instrumentation.runOnMainSync {
            val url = "https://example.test/日本"
            val prefix = "https://example.test/"
            var openedUrl: String? = null
            val view = TerminalGridView(instrumentation.targetContext).apply {
                setOnOpenLink { value ->
                    openedUrl = systems.pkt.lingon.ui.TerminalLinkOpener.createIntent(instrumentation.targetContext, value).dataString
                    true
                }
                measure(exactlyMeasureSpec(720), exactlyMeasureSpec(240))
                layout(0, 0, 720, 240)
                update(
                    snapshot = terminalSnapshot(listOf(prefix + "日\u0000本\u0000 now"), 40),
                    fontSizeSp = 14, minFontSizeSp = 8,
                    palette = TerminalPalette(defaultFg = Color.White, defaultBg = Color.Black),
                    frameSeq = 1, hostCols = 40, hostRows = 1, fitToViewWidth = false,
                    zoomFactor = DefaultTerminalZoom, panResetNonce = 0, scrollbackOffsetRows = 0,
                    imeVisible = false, isLoading = false,
                )
            }
            val lastContinuation = prefix.length + 3
            for (col in prefix.length..lastContinuation) assertEquals(url, view.getLinkAtCellForTesting(0, col))
            assertEquals(null, view.getLinkAtCellForTesting(0, lastContinuation + 1))
            dispatchSinglePointerTap(view, view.getScaledCellWidthForTesting() * (lastContinuation + 0.5f), view.getScaledCellHeightForTesting() * 0.5f)
            assertEquals(url, openedUrl)
        }
    }

    @Test
    fun osc8LabelTapTracksTargetOnlyDiffAndRemoval() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        instrumentation.runOnMainSync {
            var opened: String? = null
            var focused = false
            val label = "日\u0000本\u0000 label"
            var snapshot = TerminalSnapshot.fromProto(systems.pkt.lingon.protocol.Snapshot.newBuilder()
                .setCols(label.length).setRows(1).addAllRunes(label.map { it.code })
                .addAllHyperlinks(List(label.length) { "id=x;https://first.test" }).build())
            val view = TerminalGridView(instrumentation.targetContext).apply {
                setOnOpenLink { opened = it; true }
                setOnTap { focused = true }
                measure(exactlyMeasureSpec(720), exactlyMeasureSpec(240))
                layout(0, 0, 720, 240)
            }
            fun update(seq: Long) {
                view.update(snapshot = snapshot, fontSizeSp = 14, minFontSizeSp = 8,
                    palette = TerminalPalette(defaultFg = Color.White, defaultBg = Color.Black),
                    frameSeq = seq, hostCols = label.length, hostRows = 1, fitToViewWidth = false,
                    zoomFactor = DefaultTerminalZoom, panResetNonce = 0, scrollbackOffsetRows = 0,
                    imeVisible = false, isLoading = false)
            }
            fun tap() = dispatchSinglePointerTap(view, view.getScaledCellWidthForTesting() * 3.5f,
                view.getScaledCellHeightForTesting() * 0.5f)
            update(1)
            tap()
            assertEquals("https://first.test", opened)
            assertFalse(focused)
            snapshot = TerminalSnapshot.applyDiff(snapshot, systems.pkt.lingon.protocol.Diff.newBuilder()
                .setCols(label.length).setRows(1).addDiffRows(systems.pkt.lingon.protocol.DiffRow.newBuilder()
                    .setRow(0).addAllRunes(label.map { it.code })
                    .addAllHyperlinks(List(label.length) { "id=x;https://second.test" })).build())
            update(2)
            tap()
            assertEquals("https://second.test", opened)
            snapshot = TerminalSnapshot.applyDiff(snapshot, systems.pkt.lingon.protocol.Diff.newBuilder()
                .setCols(label.length).setRows(1).addDiffRows(systems.pkt.lingon.protocol.DiffRow.newBuilder()
                    .setRow(0).addAllRunes(label.map { it.code })).build())
            update(3)
            opened = null
            tap()
            assertEquals(null, opened)
            assertTrue("unlinked label must regain normal tap behavior", focused)
        }
    }

    private fun exactlyMeasureSpec(size: Int): Int {
        return View.MeasureSpec.makeMeasureSpec(size, View.MeasureSpec.EXACTLY)
    }

    private fun terminalSnapshot(rows: List<String>, cols: Int): TerminalSnapshot {
        val runes = IntArray(rows.size * cols) { ' '.code }
        rows.forEachIndexed { row, text ->
            text.forEachIndexed { col, char ->
                if (col < cols) {
                    runes[row * cols + col] = char.code
                }
            }
        }
        return TerminalSnapshot(
            cols = cols,
            rows = rows.size,
            runes = runes,
            modes = IntArray(rows.size * cols),
            fg = IntArray(rows.size * cols),
            bg = IntArray(rows.size * cols),
            graphemes = null,
            cursorX = 0,
            cursorY = 0,
            cursorVisible = false,
            mode = 0,
            title = "",
        )
    }

    private fun dispatchSinglePointerTap(view: View, x: Float, y: Float) {
        val startTime = SystemClock.uptimeMillis()
        view.dispatchTouchEvent(MotionEvent.obtain(startTime, startTime, MotionEvent.ACTION_DOWN, x, y, 0))
        view.dispatchTouchEvent(MotionEvent.obtain(startTime, startTime + 32, MotionEvent.ACTION_UP, x, y, 0))
    }

    private fun dispatchTwoFingerPan(view: View, firstX: Float, secondX: Float, y: Float, time: Long) {
        view.dispatchTouchEvent(MotionEvent.obtain(time, time, MotionEvent.ACTION_DOWN, firstX, y, 0))
        fun multiEvent(action: Int, x1: Float, x2: Float, eventTime: Long): MotionEvent {
            val properties = arrayOf(
                MotionEvent.PointerProperties().apply { id = 0; toolType = MotionEvent.TOOL_TYPE_FINGER },
                MotionEvent.PointerProperties().apply { id = 1; toolType = MotionEvent.TOOL_TYPE_FINGER },
            )
            val coords = arrayOf(
                MotionEvent.PointerCoords().apply { x = x1; this.y = y; pressure = 1f; size = 1f },
                MotionEvent.PointerCoords().apply { x = x2; this.y = y; pressure = 1f; size = 1f },
            )
            return MotionEvent.obtain(time, eventTime, action, 2, properties, coords, 0, 0, 1f, 1f, 0, 0, 0, 0)
        }
        view.dispatchTouchEvent(multiEvent(MotionEvent.ACTION_POINTER_DOWN or (1 shl MotionEvent.ACTION_POINTER_INDEX_SHIFT), firstX, secondX, time + 8))
        view.dispatchTouchEvent(multiEvent(MotionEvent.ACTION_MOVE, firstX - 50f, secondX - 50f, time + 24))
        view.dispatchTouchEvent(multiEvent(MotionEvent.ACTION_POINTER_UP or (1 shl MotionEvent.ACTION_POINTER_INDEX_SHIFT), firstX - 50f, secondX - 50f, time + 32))
        view.dispatchTouchEvent(MotionEvent.obtain(time, time + 40, MotionEvent.ACTION_UP, firstX - 50f, y, 0))
    }
}
