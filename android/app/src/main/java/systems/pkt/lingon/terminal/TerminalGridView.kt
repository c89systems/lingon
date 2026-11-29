package systems.pkt.lingon.terminal

import android.content.Context
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.PointF
import android.graphics.Rect
import android.graphics.RectF
import android.text.TextPaint
import android.util.AttributeSet
import android.util.LruCache
import android.util.TypedValue
import android.view.GestureDetector
import android.view.MotionEvent
import android.view.ScaleGestureDetector
import android.view.View
import android.view.ViewConfiguration
import android.view.WindowInsets
import androidx.core.view.WindowInsetsCompat
import androidx.core.content.res.ResourcesCompat
import androidx.core.graphics.ColorUtils
import androidx.compose.ui.graphics.toArgb
import systems.pkt.lingon.R
import systems.pkt.lingon.DefaultTerminalZoom
import systems.pkt.lingon.MaxTerminalRenderFontSizeSp
import systems.pkt.lingon.MaxTerminalZoom
import systems.pkt.lingon.MinTerminalFontSizeSp
import systems.pkt.lingon.MinTerminalZoom
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlin.math.abs
import kotlin.math.ceil
import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min

class TerminalGridView @JvmOverloads constructor(
    context: Context,
    attrs: AttributeSet? = null,
) : View(context, attrs) {
    private var snapshot: TerminalSnapshot? = null
    private var terminalLinks: List<TerminalLinkRange> = emptyList()
    private var palette: TerminalPalette? = null
    private var baseFontSizeSp: Int = 0
    private var minFontSizeSp: Int = MinTerminalFontSizeSp
    private var frameSeq: Long = Long.MIN_VALUE
    private var hostCols: Int = 0
    private var hostRows: Int = 0
    private var fitToViewWidth: Boolean = true
    private var viewCols: Int = 0
    private var viewRows: Int = 0
    private var zoomFactor: Float = DefaultTerminalZoom
    private var panResetNonce: Int = 0
    private var imeVisible: Boolean = false
    private var isLoading: Boolean = false
    private var followOnReadEnabled: Boolean = false
    private var localInputNonce: Long = 0
    private var hasObservedLocalInputNonce: Boolean = false
    private var pendingInputFollowNonce: Long = 0
    private var consumedInputFollowNonce: Long = 0
    private var scrollbackOffsetRows: Int = 0
    private var cameraOffsetXPx: Float = 0f
    private var cameraOffsetYPx: Float = 0f
    private var preferredCameraOffsetXPx: Float = 0f
    private var pendingViewportState: TerminalViewportState? = null
    private var restoredViewportState: TerminalViewportState? = null
    private var restoredViewportFrameSeq: Long = Long.MIN_VALUE
    private var lastViewportHeightPx: Int = 0
    private var lastScaledCellHeightPx: Float = 0f
    private var panActive: Boolean = false
    private var selectionMode: Boolean = false
    private var selection: TerminalSelection? = null
    private var selectionBeforeTouch: TerminalSelection? = null
    private var selectionDragActive: Boolean = false
    private var selectionMoved: Boolean = false
    private var selectionMultiTouch: Boolean = false
    private var selectionTouchAnchor: TerminalCell? = null
    private var selectionHandleOffset: PointF? = null
    private var selectionHold: Job? = null
    private var selectionDownX = 0f
    private var selectionDownY = 0f
    private val selectionTouchSlop = ViewConfiguration.get(context).scaledTouchSlop
    private val selectionHandles = TerminalSelectionHandles(context)
    private val selectionToolbar = TerminalSelectionToolbar(this, ::selectedText, ::selectAll)
    internal var selectionScrollDispatcher: CoroutineDispatcher = Dispatchers.Main.immediate
        set(value) {
            selectionAutoScroll.stop()
            selectionHold?.cancel()
            field = value
            selectionAutoScroll = TerminalSelectionAutoScroll(value, ::scrollSelectionAtEdge)
        }
    private var selectionAutoScroll = TerminalSelectionAutoScroll(selectionScrollDispatcher, ::scrollSelectionAtEdge)
    private var lastTouchX: Float = 0f
    private var lastTouchY: Float = 0f
    private var onViewSizeChanged: ((Int, Int) -> Unit)? = null
    private var onZoomChanged: ((Float) -> Unit)? = null
    private var onTap: (() -> Unit)? = null
    private var onOpenLink: ((String) -> Boolean)? = null
    private var onScrollback: ((Int) -> Unit)? = null
    private var scrollRemainderY: Float = 0f
    private var pendingLiveReentryRows: Int = 0
    private var pendingScrollbackEntryRows: Int = 0
    private var pendingScrollbackEntryYPx: Float = 0f
    private var lastCursorX: Int = Int.MIN_VALUE
    private var lastCursorY: Int = Int.MIN_VALUE
    private var suppressCursorFollowForScrollbackReentry: Boolean = false
    private var suppressLiveAutoFollowFrameSeq: Long? = null
    private var cameraMode: TerminalViewportMode = TerminalViewportMode.LiveBottom
    private var cursorFollowReturnMode: TerminalViewportMode = TerminalViewportMode.LiveBottom
    private var sizeChangeInvalidateCountForTesting: Int = 0
    private var hasBeenAttachedToWindow: Boolean = false

    private val gestureDetector = GestureDetector(context, object : GestureDetector.SimpleOnGestureListener() {
        override fun onDown(e: MotionEvent): Boolean {
            return true
        }

        override fun onSingleTapUp(e: MotionEvent): Boolean {
            if (!tryOpenLinkAt(e.x, e.y)) {
                performClick()
            }
            return true
        }

        override fun onScroll(
            e1: MotionEvent?,
            e2: MotionEvent,
            distanceX: Float,
            distanceY: Float,
        ): Boolean {
            if (scaleDetector.isInProgress || shouldUseTouchPan()) {
                return false
            }
            if (kotlin.math.abs(distanceY) < kotlin.math.abs(distanceX)) {
                return false
            }
            if (scaledCellHeight <= 0f) {
                return false
            }
            // Natural terminal panning: finger down reveals older lines.
            scrollRemainderY -= distanceY
            val deltaRows = (scrollRemainderY / scaledCellHeight).toInt()
            if (deltaRows != 0) {
                scrollRemainderY -= deltaRows * scaledCellHeight
                onScrollback?.invoke(deltaRows)
            }
            return true
        }
    })

    private val scaleDetector = ScaleGestureDetector(context, object : ScaleGestureDetector.SimpleOnScaleGestureListener() {
        override fun onScaleBegin(detector: ScaleGestureDetector): Boolean {
            restoredViewportState = null
            restoredViewportFrameSeq = Long.MIN_VALUE
            panActive = false
            cameraMode = TerminalViewportMode.Manual
            cursorFollowReturnMode = TerminalViewportMode.Manual
            return true
        }

        override fun onScale(detector: ScaleGestureDetector): Boolean {
            val current = zoomFactor
            val normalized = normalizeZoom(current * detector.scaleFactor)
            if (abs(normalized - current) > zoomEpsilon) {
                val oldScaledCellWidth = scaledCellWidth
                val oldScaledCellHeight = scaledCellHeight
                val focusCellX = if (oldScaledCellWidth > 0f) {
                    (cameraOffsetXPx + detector.focusX) / oldScaledCellWidth
                } else {
                    0f
                }
                val focusCellY = if (oldScaledCellHeight > 0f) {
                    (cameraOffsetYPx + detector.focusY) / oldScaledCellHeight
                } else {
                    0f
                }

                zoomFactor = normalized
                updateLayout()
                if (scaledCellWidth > 0f) {
                    cameraOffsetXPx = focusCellX * scaledCellWidth - detector.focusX
                    preferredCameraOffsetXPx = cameraOffsetXPx
                }
                if (scaledCellHeight > 0f) {
                    cameraOffsetYPx = focusCellY * scaledCellHeight - detector.focusY
                }
                clampCameraOffsets(resetScrollRemainder = true)
                invalidate()
                onZoomChanged?.invoke(normalized)
            }
            return true
        }
    })

    private val bgPaint = Paint(Paint.ANTI_ALIAS_FLAG)
    private val linePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        strokeWidth = 1f
        style = Paint.Style.STROKE
    }

    private var paintNormal: TextPaint = TextPaint(Paint.ANTI_ALIAS_FLAG)
    private var paintBold: TextPaint = TextPaint(Paint.ANTI_ALIAS_FLAG)
    private var paintItalic: TextPaint = TextPaint(Paint.ANTI_ALIAS_FLAG)
    private var paintBoldItalic: TextPaint = TextPaint(Paint.ANTI_ALIAS_FLAG)
    private val glyphBounds = LruCache<GlyphKey, Rect>(512)

    private var cellWidth = 0f
    private var cellHeight = 0f
    private var baseline = 0f
    private var scaledCellWidth = 0f
    private var scaledCellHeight = 0f
    private var renderScaleX = 1f
    private var renderScaleY = 1f

    init {
        isFocusable = false
        isFocusableInTouchMode = false
        isClickable = true
    }

    override fun onAttachedToWindow() {
        super.onAttachedToWindow()
        hasBeenAttachedToWindow = true
    }

    override fun onDetachedFromWindow() {
        selectionToolbar.dismiss()
        resetSelectionGesture()
        super.onDetachedFromWindow()
    }

    fun update(
        snapshot: TerminalSnapshot?,
        fontSizeSp: Int,
        minFontSizeSp: Int,
        palette: TerminalPalette,
        frameSeq: Long,
        hostCols: Int,
        hostRows: Int,
        fitToViewWidth: Boolean,
        zoomFactor: Float,
        panResetNonce: Int,
        scrollbackOffsetRows: Int,
        imeVisible: Boolean,
        isLoading: Boolean,
        followOnReadEnabled: Boolean = false,
        localInputNonce: Long = 0,
    ) {
        var invalidate = false
        var snapshotChanged = false
        var frameSeqChanged = false
        if (this.snapshot !== snapshot) {
            val previous = this.snapshot
            val historyDelta = scrollbackOffsetRows - this.scrollbackOffsetRows
            val historyResize = previous != null && snapshot != null && previous.cols == snapshot.cols &&
                snapshot.rows - previous.rows == historyDelta
            if (previous == null || snapshot == null || previous.cols != snapshot.cols || (!historyResize && previous.rows != snapshot.rows)) {
                if (selectionMode) clearSelection()
            } else if (historyDelta != 0) {
                val hadSelection = selection != null
                selection = selection?.shiftedRows(historyDelta, snapshot.rows)
                selectionBeforeTouch = selectionBeforeTouch?.shiftedRows(historyDelta, snapshot.rows)
                selectionTouchAnchor = selectionTouchAnchor?.shiftedRows(historyDelta, snapshot.rows)
                if (hadSelection && selection == null) clearSelection()
            }
            this.snapshot = snapshot
            snapshotChanged = true
            if (snapshot == null) {
                cameraMode = TerminalViewportMode.LiveBottom
                cursorFollowReturnMode = TerminalViewportMode.LiveBottom
            }
            invalidate = true
        }
        if (this.palette !== palette) {
            this.palette = palette
            invalidate = true
        }
        if (this.baseFontSizeSp != fontSizeSp) {
            this.baseFontSizeSp = fontSizeSp
            invalidate = true
        }
        if (this.minFontSizeSp != minFontSizeSp) {
            this.minFontSizeSp = minFontSizeSp
            invalidate = true
        }
        if (this.frameSeq != frameSeq) {
            this.frameSeq = frameSeq
            frameSeqChanged = true
            restoredViewportState = null
            restoredViewportFrameSeq = Long.MIN_VALUE
            if (suppressLiveAutoFollowFrameSeq != frameSeq) {
                suppressLiveAutoFollowFrameSeq = null
            }
            invalidate = true
        }
        TerminalLinks.refreshForUpdate(snapshot, snapshotChanged, frameSeqChanged)?.let {
            terminalLinks = it
        }
        if (this.hostCols != hostCols) {
            this.hostCols = hostCols
            invalidate = true
        }
        if (this.hostRows != hostRows) {
            this.hostRows = hostRows
            invalidate = true
        }
        if (this.fitToViewWidth != fitToViewWidth) {
            this.fitToViewWidth = fitToViewWidth
            invalidate = true
        }
        if (this.zoomFactor != zoomFactor) {
            this.zoomFactor = zoomFactor
            invalidate = true
        }
        if (panResetNonce > this.panResetNonce) {
            this.panResetNonce = panResetNonce
            resetPan()
            invalidate = true
        } else if (this.panResetNonce != panResetNonce) {
            this.panResetNonce = panResetNonce
        }
        if (this.scrollbackOffsetRows != scrollbackOffsetRows) {
            val nextScrollbackOffsetRows = scrollbackOffsetRows.coerceAtLeast(0)
            applyScrollbackOffsetChange(previousOffsetRows = this.scrollbackOffsetRows, nextOffsetRows = nextScrollbackOffsetRows)
            this.scrollbackOffsetRows = nextScrollbackOffsetRows
            invalidate = true
        }
        if (this.imeVisible != imeVisible) {
            this.imeVisible = imeVisible
            invalidate = true
        }
        if (this.isLoading != isLoading) {
            this.isLoading = isLoading
            invalidate = true
        }
        if (this.followOnReadEnabled != followOnReadEnabled) {
            if (this.followOnReadEnabled && !followOnReadEnabled) {
                val returnMode = cursorFollowReturnMode.takeUnless { it == TerminalViewportMode.CursorFollow }
                    ?: TerminalViewportMode.LiveBottom
                if (cameraMode == TerminalViewportMode.CursorFollow) {
                    cameraMode = returnMode
                }
                cursorFollowReturnMode = returnMode
            }
            this.followOnReadEnabled = followOnReadEnabled
            invalidate = true
        }
        if (!hasObservedLocalInputNonce) {
            this.localInputNonce = localInputNonce
            hasObservedLocalInputNonce = true
        } else if (this.localInputNonce != localInputNonce) {
            this.localInputNonce = localInputNonce
            pendingInputFollowNonce = localInputNonce
            invalidate = true
        }
        if (invalidate) {
            updateLayout()
            applyPendingViewportRestoreIfReady()
            applyCameraMode()
            if (selectionDragActive && selectionMoved) updateSelectionFocus()
            updateSelectionAutoScroll()
            invalidate()
        }
    }

    fun setOnViewSizeChanged(listener: ((Int, Int) -> Unit)?) {
        onViewSizeChanged = listener
    }

    fun setOnZoomChanged(listener: ((Float) -> Unit)?) {
        onZoomChanged = listener
    }

    fun setOnTap(listener: (() -> Unit)?) {
        onTap = listener
    }

    fun setOnOpenLink(listener: ((String) -> Boolean)?) {
        onOpenLink = listener
    }

    fun setOnScrollback(listener: ((Int) -> Unit)?) {
        onScrollback = listener
    }

    fun setSelectionMode(enabled: Boolean) {
        if (selectionMode == enabled) return
        selectionMode = enabled
        // One-finger drags select in FN mode; only a real pinch should zoom.
        scaleDetector.isQuickScaleEnabled = !enabled
        clearSelection()
        invalidate()
    }

    fun copySelectedText() = selectionToolbar.copy()

    fun setOnSelectionPaste(listener: ((String) -> Unit)?) {
        selectionToolbar.onPaste = listener
    }

    fun selectedText(): String? {
        val currentSelection = selection ?: return null
        val currentSnapshot = snapshot ?: return null
        return currentSelection.extractText(currentSnapshot)
    }

    fun getViewCols(): Int = viewCols

    fun getViewRows(): Int = viewRows

    fun getRenderScaleX(): Float = renderScaleX

    fun getRenderScaleY(): Float = renderScaleY

    fun getCameraOffsetXForTesting(): Float = cameraOffsetXPx

    fun getPreferredCameraOffsetXForTesting(): Float = preferredCameraOffsetXPx

    fun getCameraOffsetYForTesting(): Float = cameraOffsetYPx

    fun getCameraDiagnosticsForTesting(): String =
        "mode=$cameraMode return=$cursorFollowReturnMode frame=$frameSeq " +
            "restored=$restoredViewportState suppress=$suppressLiveAutoFollowFrameSeq"

    fun getScaledCellWidthForTesting(): Float = scaledCellWidth

    fun getScaledCellHeightForTesting(): Float = scaledCellHeight

    fun getViewportHeightForTesting(): Int = effectiveViewportHeightPx()

    fun getPhysicalHeightForTesting(): Int = height

    internal fun getSelectionHandleBoundsForTesting(edge: SelectionHandle): Rect? =
        selectionHandleLayouts().firstOrNull { it.edge == edge }?.bounds

    fun getSizeChangeInvalidateCountForTesting(): Int = sizeChangeInvalidateCountForTesting

    fun getLinkAtCellForTesting(row: Int, col: Int): String? {
        return linkAt(row, col)?.url
    }

    fun getVisibleStartRow(): Int {
        val snap = snapshot ?: return 0
        val rows = snap.rows
        val viewportHeightPx = effectiveViewportHeightPx()
        if (rows <= 0 || scaledCellHeight <= 0f || viewportHeightPx <= 0) return 0
        val maxRows = ceil(viewportHeightPx / scaledCellHeight).toInt().coerceAtLeast(0)
        val visibleRows = if (maxRows <= 0) rows else minOf(rows, maxRows)
        val maxOffsetRows = max(0, rows - visibleRows)
        val startRow = floor(cameraOffsetYPx.coerceAtLeast(0f) / scaledCellHeight).toInt()
        return startRow.coerceIn(0, maxOffsetRows)
    }

    fun getVisibleEndRowExclusive(): Int {
        val snap = snapshot ?: return 0
        val rows = snap.rows
        val viewportHeightPx = effectiveViewportHeightPx()
        if (rows <= 0 || scaledCellHeight <= 0f || viewportHeightPx <= 0) return 0
        val maxRows = ceil(viewportHeightPx / scaledCellHeight).toInt().coerceAtLeast(0)
        val visibleRows = if (maxRows <= 0) rows else minOf(rows, maxRows)
        return (getVisibleStartRow() + visibleRows).coerceAtMost(rows)
    }

    fun captureViewportState(): TerminalViewportState {
        val capturedMode = if (cameraMode == TerminalViewportMode.CursorFollow && !followOnReadEnabled) {
            cursorFollowReturnMode
        } else {
            cameraMode
        }
        return TerminalViewportState(
            cameraOffsetXPx = cameraOffsetXPx,
            preferredCameraOffsetXPx = preferredCameraOffsetXPx,
            cameraOffsetYPx = cameraOffsetYPx,
            scrollRemainderY = scrollRemainderY,
            viewportHeightPx = effectiveViewportHeightPx(),
            scaledCellHeightPx = scaledCellHeight,
            totalRows = snapshot?.rows ?: 0,
            mode = capturedMode,
        )
    }

    fun scheduleViewportRestore(state: TerminalViewportState?) {
        pendingViewportState = state
    }

    fun applyScheduledViewportRestoreIfReady() {
        applyPendingViewportRestoreIfReady()
    }

    fun restoreViewportState(state: TerminalViewportState?) {
        if (state == null) return
        pendingViewportState = null
        applyViewportRestore(state)
    }

    private fun applyPendingViewportRestoreIfReady() {
        val state = pendingViewportState ?: return
        val viewportHeightPx = effectiveViewportHeightPx()
        if (viewportHeightPx <= 0 || scaledCellHeight <= 0f) return
        if (snapshot == null) return
        if (frameSeq == Long.MIN_VALUE) return
        pendingViewportState = null
        applyViewportRestore(state)
    }

    private fun applyCameraMode() {
        if (pendingViewportState != null || restoredViewportState != null) return
        val viewportHeightPx = effectiveViewportHeightPx()
        if (viewportHeightPx <= 0 || scaledCellHeight <= 0f) return
        val snap = snapshot ?: return
        if (snap.rows <= 0) return
        when (cameraMode) {
            TerminalViewportMode.LiveBottom -> {
                cameraOffsetYPx = TerminalViewportPolicy.bottomAlignedCameraOffsetY(
                    totalRows = snap.rows,
                    scaledCellHeightPx = scaledCellHeight,
                    viewportHeightPx = viewportHeightPx,
                )
                scrollRemainderY = 0f
            }
            TerminalViewportMode.Manual,
            TerminalViewportMode.CursorFollow -> Unit
        }
        clampCameraOffsets(resetScrollRemainder = false)
    }

    private fun applyViewportRestore(state: TerminalViewportState) {
        restoredViewportState = state
        restoredViewportFrameSeq = frameSeq
        cameraOffsetXPx = state.cameraOffsetXPx
        preferredCameraOffsetXPx = state.preferredCameraOffsetXPx
        cameraMode = state.mode
        cursorFollowReturnMode = state.mode
        cameraOffsetYPx = if (state.mode == TerminalViewportMode.LiveBottom) {
            TerminalViewportPolicy.bottomAlignedCameraOffsetY(
                totalRows = snapshot?.rows ?: 0,
                scaledCellHeightPx = scaledCellHeight,
                viewportHeightPx = effectiveViewportHeightPx(),
            )
        } else {
            TerminalViewportPolicy.restoreCameraOffsetY(
                savedCameraOffsetYPx = state.cameraOffsetYPx,
                savedViewportHeightPx = state.viewportHeightPx,
                savedScaledCellHeightPx = state.scaledCellHeightPx,
                savedTotalRows = state.totalRows,
                nextViewportHeightPx = effectiveViewportHeightPx(),
                nextScaledCellHeightPx = scaledCellHeight,
                nextTotalRows = snapshot?.rows ?: 0,
            )
        }
        scrollRemainderY = if (state.mode == TerminalViewportMode.LiveBottom) 0f else state.scrollRemainderY
        snapshot?.takeIf { it.cursorVisible }?.let { snap ->
            lastCursorX = snap.cursorX
            lastCursorY = snap.cursorY
        }
        suppressLiveAutoFollowFrameSeq = if (state.mode == TerminalViewportMode.Manual) frameSeq else null
        clampCameraOffsets(resetScrollRemainder = false)
        invalidate()
    }

    override fun onApplyWindowInsets(insets: WindowInsets): WindowInsets {
        val previousViewportHeightPx = lastViewportHeightPx
        val result = super.onApplyWindowInsets(insets)
        if (effectiveViewportHeightPx() != previousViewportHeightPx) {
            updateLayout()
            applyPendingViewportRestoreIfReady()
            invalidate()
        }
        return result
    }

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        updateLayout()
        applyPendingViewportRestoreIfReady()
        sizeChangeInvalidateCountForTesting += 1
        invalidate()
    }

    override fun performClick(): Boolean {
        super.performClick()
        onTap?.invoke()
        return true
    }

    override fun onTouchEvent(event: MotionEvent): Boolean {
        if (selectionMode) {
            scaleDetector.onTouchEvent(event)
            return onSelectionTouchEvent(event)
        }
        scaleDetector.onTouchEvent(event)
        gestureDetector.onTouchEvent(event)
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                lastTouchX = event.x
                lastTouchY = event.y
                panActive = shouldUseTouchPan()
            }
            MotionEvent.ACTION_MOVE -> {
                if (panActive && !scaleDetector.isInProgress) {
                    val dx = event.x - lastTouchX
                    val dy = event.y - lastTouchY
                    applyPanDelta(dx, dy)
                    lastTouchX = event.x
                    lastTouchY = event.y
                }
            }
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                panActive = false
            }
        }
        return true
    }

    private fun resetSelectionGesture() {
        selectionAutoScroll.stop()
        selectionHold?.cancel()
        selectionHold = null
        selectionBeforeTouch = null
        selectionTouchAnchor = null
        selectionHandleOffset = null
        selectionDragActive = false
        selectionMoved = false
        selectionMultiTouch = false
        panActive = false
    }

    private fun updateSelectionFocus() {
        val anchor = selectionTouchAnchor ?: return
        val offset = selectionHandleOffset
        val focus = cellAtScreenPoint(
            selectionFocusCoordinate(lastTouchX, selectionDownX, offset?.x ?: 0f, width, scaledCellWidth),
            selectionFocusCoordinate(
                lastTouchY, selectionDownY, offset?.y ?: 0f, effectiveViewportHeightPx(), scaledCellHeight,
            ),
        ) ?: return
        selection = TerminalSelection(anchor, focus)
        invalidate()
    }

    private fun selectionFocusCoordinate(
        touch: Float,
        grab: Float,
        offset: Float,
        viewportSize: Int,
        cellSize: Float,
    ): Float {
        if (offset == 0f) return touch
        val towardStart = offset > 0f
        val lastPixel = viewportSize - 1f
        val grabDistance = if (towardStart) grab else lastPixel - grab
        val taperWidth = minOf(grabDistance, abs(offset) + cellSize)
        if (taperWidth <= 0f) return touch + offset
        // Keep the grab stable, then reduce the offset as the finger approaches
        // the edge that the offset would otherwise make unreachable.
        val distanceToEdge = if (towardStart) touch else lastPixel - touch
        val fraction = (distanceToEdge / taperWidth).coerceIn(0f, 1f)
        return touch + offset * fraction
    }

    private fun clearSelection() {
        selection = null
        selectionToolbar.dismiss()
        resetSelectionGesture()
    }

    private fun selectAll() {
        val snap = snapshot ?: return
        if (snap.cols <= 0 || snap.rows <= 0) return
        selection = TerminalSelection(TerminalCell(0, 0), TerminalCell(snap.rows - 1, snap.cols - 1))
        invalidate()
    }

    private fun cellBounds(cell: TerminalCell): RectF {
        val left = cell.col * scaledCellWidth - cameraOffsetXPx
        val top = cell.row * scaledCellHeight - cameraOffsetYPx
        val span = if (snapshot?.isWideContinuation(cell.row, cell.col + 1) == true) 2 else 1
        return RectF(left, top, left + span * scaledCellWidth, top + scaledCellHeight)
    }

    private fun selectionHandleLayouts(): List<TerminalSelectionHandles.Handle> {
        val range = selection ?: return emptyList()
        val viewportHeight = effectiveViewportHeightPx()
        val start = selectionHandles.layout(SelectionHandle.Start, cellBounds(range.start), width, viewportHeight)
        val end = selectionHandles.layout(SelectionHandle.End, cellBounds(range.end), width, viewportHeight)
        if (start != null && end != null) selectionHandles.separate(start, end, width)
        return listOfNotNull(start, end)
    }

    private fun beginSelectionTouch(x: Float, y: Float) {
        val range = selection
        val handle = selectionHandles.hit(selectionHandleLayouts(), x, y, selectionTouchSlop)
        if (range != null && handle != null) {
            val (moving, fixed) = if (handle == SelectionHandle.Start) range.start to range.end else range.end to range.start
            val cell = cellBounds(moving)
            // A handle sits beside the text. Keep the original grab offset so
            // its first movement does not jump to the row under the finger.
            selectionHandleOffset = PointF(
                cell.left + scaledCellWidth / 2f - x,
                cell.centerY() - y,
            )
            selectionTouchAnchor = fixed
            selectionDragActive = true
            return
        }
        val cell = cellAtScreenPoint(x, y) ?: return
        selectionTouchAnchor = cell
        selectionDragActive = true
        if (range == null) selection = TerminalSelection(cell, cell)
        if (range?.contains(cell.row, cell.col) == true) {
            selectionHold = CoroutineScope(selectionScrollDispatcher).launch {
                delay(ViewConfiguration.getLongPressTimeout().toLong())
                val anchor = selectionTouchAnchor ?: return@launch
                if (selection?.contains(anchor.row, anchor.col) != true) return@launch
                val bounds = Rect()
                cellBounds(anchor).roundOut(bounds)
                if (bounds.intersect(0, 0, width, effectiveViewportHeightPx()) && selectionToolbar.show(bounds)) {
                    selectionDragActive = false
                    performHapticFeedback(android.view.HapticFeedbackConstants.LONG_PRESS)
                }
            }
        }
    }

    private fun selectionEdgeX(): Int = TerminalSelectionAutoScroll.edgeDirection(lastTouchX, width.toFloat(), max(scaledCellWidth, (24f * resources.displayMetrics.density)))
    private fun selectionEdgeY(): Int = TerminalSelectionAutoScroll.edgeDirection(lastTouchY, effectiveViewportHeightPx().toFloat(), max(scaledCellHeight, (24f * resources.displayMetrics.density)))

    private fun updateSelectionAutoScroll() {
        if (selectionMode && selectionDragActive && selectionMoved && selection != null &&
            (selectionEdgeX() != 0 || selectionEdgeY() != 0)) {
            selectionAutoScroll.start()
        } else {
            selectionAutoScroll.stop()
        }
    }

    private fun scrollSelectionAtEdge(): Boolean {
        if (!selectionMode || !selectionDragActive || !selectionMoved || selection == null) return false
        val snap = snapshot ?: return false
        val maxX = max(0f, snap.cols * scaledCellWidth - width)
        val maxY = max(0f, snap.rows * scaledCellHeight - effectiveViewportHeightPx())
        var x = selectionEdgeX()
        var y = selectionEdgeY()
        if ((x < 0 && cameraOffsetXPx <= 0f) || (x > 0 && cameraOffsetXPx >= maxX)) x = 0
        if (y < 0 && cameraOffsetYPx <= 0f && (onScrollback == null || pendingScrollbackEntryRows > 0)) y = 0
        if (y > 0 && cameraOffsetYPx >= maxY) y = 0
        if (x == 0 && y == 0) return false
        applyPanDelta(-x * scaledCellWidth, -y * scaledCellHeight)
        updateSelectionFocus()
        return true
    }

    private fun onSelectionTouchEvent(event: MotionEvent): Boolean {
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                selectionToolbar.dismiss()
                resetSelectionGesture()
                pendingScrollbackEntryRows = 0
                pendingScrollbackEntryYPx = 0f
                selectionBeforeTouch = selection
                beginSelectionTouch(event.x, event.y)
                selectionDownX = event.x
                selectionDownY = event.y
                lastTouchX = event.x
                lastTouchY = event.y
                restoredViewportState = null
                restoredViewportFrameSeq = Long.MIN_VALUE
                cameraMode = TerminalViewportMode.Manual
                cursorFollowReturnMode = TerminalViewportMode.Manual
                invalidate()
            }
            MotionEvent.ACTION_POINTER_DOWN -> {
                selectionHold?.cancel()
                selectionToolbar.dismiss()
                if (!selectionMultiTouch && !selectionMoved) selection = selectionBeforeTouch
                // A second finger freezes the range just drawn, rather than
                // rolling it back to the range from before this gesture.
                selectionBeforeTouch = selection
                selectionMultiTouch = true
                selectionDragActive = false
                selectionAutoScroll.stop()
                panActive = true
                cameraMode = TerminalViewportMode.Manual
                cursorFollowReturnMode = TerminalViewportMode.Manual
                lastTouchX = pointerCenterX(event)
                lastTouchY = pointerCenterY(event)
                invalidate()
            }
            MotionEvent.ACTION_MOVE -> {
                if (selectionMultiTouch && event.pointerCount >= 2) {
                    val x = pointerCenterX(event)
                    val y = pointerCenterY(event)
                    if (!scaleDetector.isInProgress) applyPanDelta(x - lastTouchX, y - lastTouchY)
                    lastTouchX = x
                    lastTouchY = y
                } else if (selectionDragActive) {
                    lastTouchX = event.x
                    lastTouchY = event.y
                    if (!selectionMoved && (abs(event.x - selectionDownX) > selectionTouchSlop ||
                        abs(event.y - selectionDownY) > selectionTouchSlop)) {
                        selectionMoved = true
                        selectionHold?.cancel()
                    }
                    if (selectionMoved) updateSelectionFocus()
                    updateSelectionAutoScroll()
                }
            }
            MotionEvent.ACTION_POINTER_UP -> {
                // Recenter on surviving fingers, avoiding a jump when one of
                // three fingers lifts. The final finger never resumes selection.
                panActive = event.pointerCount > 2
                selectionDragActive = false
                lastTouchX = pointerCenterX(event, event.actionIndex)
                lastTouchY = pointerCenterY(event, event.actionIndex)
            }
            MotionEvent.ACTION_UP -> {
                if (selectionDragActive) {
                    lastTouchX = event.x
                    lastTouchY = event.y
                    if (selectionMoved || selectionHandleOffset != null) updateSelectionFocus() else {
                        val anchor = selectionTouchAnchor
                        val focus = cellAtScreenPoint(event.x, event.y)
                        if (anchor != null && focus != null) selection = TerminalSelection(anchor, focus)
                        // Confirm a short, precise cell drag on lift, while a
                        // held first finger remains harmless to an old range.
                        if (anchor == focus) performClick()
                    }
                }
                resetSelectionGesture()
                invalidate()
            }
            MotionEvent.ACTION_CANCEL -> {
                if (!selectionMultiTouch) selection = selectionBeforeTouch
                resetSelectionGesture()
                invalidate()
            }
        }
        return true
    }

    private fun pointerCenterX(event: MotionEvent, excluded: Int = -1): Float =
        (0 until event.pointerCount).filter { it != excluded }.map { event.getX(it) }.average().toFloat()

    private fun pointerCenterY(event: MotionEvent, excluded: Int = -1): Float =
        (0 until event.pointerCount).filter { it != excluded }.map { event.getY(it) }.average().toFloat()

    private fun cellAtScreenPoint(x: Float, y: Float): TerminalCell? {
        val snap = snapshot ?: return null
        if (snap.cols <= 0 || snap.rows <= 0 ||
            scaledCellWidth <= 0f || scaledCellHeight <= 0f || width <= 0 || effectiveViewportHeightPx() <= 0) return null
        var col = floor((cameraOffsetXPx + x.coerceIn(0f, width.toFloat() - 1f)) / scaledCellWidth)
            .toInt().coerceIn(0, snap.cols - 1)
        val row = floor((cameraOffsetYPx + y.coerceIn(0f, effectiveViewportHeightPx().toFloat() - 1f)) / scaledCellHeight)
            .toInt().coerceIn(0, snap.rows - 1)
        if (col > 0) {
            if (snap.isWideContinuation(row, col)) {
                col -= 1
            }
        }
        return TerminalCell(row, col)
    }

    private fun shouldUseTouchPan(): Boolean {
        val snap = snapshot ?: return false
        if (scaledCellWidth <= 0f || scaledCellHeight <= 0f) return false
        val viewportHeightPx = effectiveViewportHeightPx()
        if (viewportHeightPx <= 0) return false
        if (snap.cols * scaledCellWidth > width.toFloat() + 0.5f) return true
        if (snap.rows * scaledCellHeight > viewportHeightPx.toFloat() + 0.5f) return true
        return scrollbackOffsetRows > 0 || onScrollback != null
    }

    private fun tryOpenLinkAt(xPx: Float, yPx: Float): Boolean {
        val link = linkAtScreenPoint(xPx, yPx) ?: return false
        return onOpenLink?.invoke(link.url) == true
    }

    private fun linkAtScreenPoint(xPx: Float, yPx: Float): TerminalLinkRange? {
        val snap = snapshot ?: return null
        if (xPx < 0f || xPx >= width.toFloat()) return null
        val viewportHeightPx = effectiveViewportHeightPx()
        if (yPx < 0f || yPx >= viewportHeightPx.toFloat()) return null
        if (scaledCellWidth <= 0f || scaledCellHeight <= 0f) return null
        val maxOffsetXPx = max(0f, (snap.cols * scaledCellWidth) - width.toFloat())
        val maxOffsetYPx = max(0f, (snap.rows * scaledCellHeight) - viewportHeightPx.toFloat())
        val col = floor((cameraOffsetXPx.coerceIn(0f, maxOffsetXPx) + xPx) / scaledCellWidth).toInt()
        val row = floor((cameraOffsetYPx.coerceIn(0f, maxOffsetYPx) + yPx) / scaledCellHeight).toInt()
        return linkAt(row, col)
    }

    private fun linkAt(row: Int, col: Int): TerminalLinkRange? {
        if (row < 0 || col < 0) return null
        return terminalLinks.firstOrNull { it.contains(row, col) }
    }

    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        val snap = snapshot ?: return
        val pal = palette ?: return
        val viewportHeightPx = effectiveViewportHeightPx()
        if (viewportHeightPx != lastViewportHeightPx) {
            updateLayout()
            applyPendingViewportRestoreIfReady()
        }
        val cols = snap.cols
        val rows = snap.rows
        if (cols <= 0 || rows <= 0) return
        val cellW = cellWidth
        val cellH = cellHeight
        val scaledW = scaledCellWidth
        val scaledH = scaledCellHeight
        if (cellW <= 0f || cellH <= 0f || scaledW <= 0f || scaledH <= 0f) return

        val maxCols = floor(width / scaledW).toInt().coerceAtLeast(0)
        val maxRows = ceil(viewportHeightPx / scaledH).toInt().coerceAtLeast(0)
        val visibleCols = if (maxCols <= 0) cols else minOf(cols, maxCols)
        val visibleRows = if (maxRows <= 0) rows else minOf(rows, maxRows)
        val maxOffsetXPx = max(0f, (cols * scaledW) - width.toFloat())
        val maxOffsetYPx = max(0f, (rows * scaledH) - viewportHeightPx.toFloat())
        if ((isLoading || scrollbackOffsetRows > 0) && cameraMode == TerminalViewportMode.CursorFollow) {
            cameraMode = cursorFollowReturnMode
        }
        val suppressLiveAutoFollow = suppressLiveAutoFollowFrameSeq == frameSeq || (selectionMode && selection != null)
        var inputFollowApplied = false
        if (snap.cursorVisible) {
            val cursorX = snap.cursorX.coerceIn(0, cols - 1)
            val cursorY = snap.cursorY.coerceIn(0, rows - 1)
            val cursorMoved = cursorX != lastCursorX || cursorY != lastCursorY
            val inputFollowArmed = pendingInputFollowNonce > consumedInputFollowNonce
            if (
                !isLoading &&
                scrollbackOffsetRows <= 0 &&
                !suppressCursorFollowForScrollbackReentry &&
                !suppressLiveAutoFollow
            ) {
                if (TerminalViewportPolicy.shouldApplyKeyboardCursorFollow(inputFollowArmed, cursorMoved)) {
                    if (cameraMode != TerminalViewportMode.CursorFollow) {
                        cursorFollowReturnMode = cameraMode
                    }
                    cameraMode = TerminalViewportMode.CursorFollow
                    inputFollowApplied = true
                } else if (followOnReadEnabled && cursorMoved) {
                    if (cameraMode != TerminalViewportMode.CursorFollow) {
                        cursorFollowReturnMode = cameraMode
                    }
                    cameraMode = TerminalViewportMode.CursorFollow
                }
            }
            suppressCursorFollowForScrollbackReentry = false
            lastCursorX = cursorX
            lastCursorY = cursorY
        } else {
            lastCursorX = Int.MIN_VALUE
            lastCursorY = Int.MIN_VALUE
            suppressCursorFollowForScrollbackReentry = false
            if (cameraMode == TerminalViewportMode.CursorFollow && !followOnReadEnabled) {
                cameraMode = cursorFollowReturnMode
            }
        }
        if (snap.cursorVisible && cameraMode == TerminalViewportMode.CursorFollow && !suppressLiveAutoFollow) {
            val adjustedX = TerminalViewportPolicy.autoFollowCursorCameraOffsetX(
                panActive = panActive,
                scrollbackOffsetRows = scrollbackOffsetRows,
                cameraOffsetXPx = cameraOffsetXPx,
                preferredCameraOffsetXPx = preferredCameraOffsetXPx,
                scaledCellWidthPx = scaledW,
                viewportWidthPx = width,
                totalCols = cols,
                cursorX = snap.cursorX,
            )
            cameraOffsetXPx = adjustedX
        }
        val cameraX = cameraOffsetXPx.coerceIn(0f, maxOffsetXPx)
        var cameraY = cameraOffsetYPx.coerceIn(0f, maxOffsetYPx)
        if (cameraX != cameraOffsetXPx || cameraY != cameraOffsetYPx) {
            cameraOffsetXPx = cameraX
            cameraOffsetYPx = cameraY
        }
        preferredCameraOffsetXPx = preferredCameraOffsetXPx.coerceIn(0f, maxOffsetXPx)
        if (!suppressLiveAutoFollow && cameraMode == TerminalViewportMode.LiveBottom) {
            cameraY = TerminalViewportPolicy.bottomAlignedCameraOffsetY(
                totalRows = rows,
                scaledCellHeightPx = scaledH,
                viewportHeightPx = viewportHeightPx,
            )
            if (cameraY != cameraOffsetYPx) {
                cameraOffsetYPx = cameraY
            }
        }
        val panOffsetCols = floor(cameraX / scaledW).toInt()
        val panOffsetRows = floor(cameraY / scaledH).toInt()
        val maxOffsetRows = max(0, rows - visibleRows)
        var followCameraYPx: Float? = null
        val cursorY = if (snap.cursorVisible) snap.cursorY.coerceIn(0, rows - 1) else rows - 1
        val startRow = if (isLoading) {
            panOffsetRows.coerceIn(0, maxOffsetRows)
        } else if (
            !suppressLiveAutoFollow &&
            snap.cursorVisible &&
            cameraMode == TerminalViewportMode.CursorFollow
        ) {
            followCameraYPx = TerminalViewportPolicy.autoFollowCursorCameraOffsetY(
                cameraOffsetYPx = cameraY,
                scaledCellHeightPx = scaledH,
                viewportHeightPx = viewportHeightPx,
                totalRows = rows,
                cursorY = cursorY,
            )
            floor(followCameraYPx / scaledH).toInt().coerceIn(0, maxOffsetRows)
        } else {
            panOffsetRows.coerceIn(0, maxOffsetRows)
        }
        val startCol = floor(cameraX / scaledW).toInt().coerceIn(0, max(0, cols - 1))
        val effectiveOffsetX = cameraX
        val effectiveOffsetY = followCameraYPx ?: if (startRow != panOffsetRows.coerceIn(0, maxOffsetRows)) {
            startRow * scaledH
        } else {
            cameraY
        }
        if (effectiveOffsetY != cameraOffsetYPx) {
            cameraOffsetYPx = effectiveOffsetY
        }
        if (inputFollowApplied) {
            consumedInputFollowNonce = pendingInputFollowNonce
            if (!followOnReadEnabled) {
                cameraMode = cursorFollowReturnMode
            }
        }
        val fracX = effectiveOffsetX - (startCol * scaledW)
        val fracY = effectiveOffsetY - (startRow * scaledH)
        val renderCols = minOf(
            cols - startCol,
            ((width + fracX) / scaledW).toInt() + 2,
        ).coerceAtLeast(1)
        val renderRows = minOf(
            rows - startRow,
            ((viewportHeightPx + fracY) / scaledH).toInt() + 2,
        ).coerceAtLeast(1)
        val endColExclusive = (startCol + renderCols).coerceAtMost(cols)
        val endRowExclusive = (startRow + renderRows).coerceAtMost(rows)

        bgPaint.color = pal.defaultBg.toArgb()
        canvas.drawRect(0f, 0f, width.toFloat(), height.toFloat(), bgPaint)

        canvas.save()
        // Scaled/translated rendering can produce negative origins; keep all paint strictly in-view.
        canvas.clipRect(0f, 0f, width.toFloat(), viewportHeightPx.toFloat())
        canvas.scale(renderScaleX, renderScaleY)
        canvas.translate(
            -(startCol * cellW + (fracX / renderScaleX)),
            -(startRow * cellH + (fracY / renderScaleY)),
        )

        val underlineY = cellH - 2f
        var y = startRow
        while (y < endRowExclusive) {
            // The viewport can start on the second cell of a wide glyph.
            var x = if (snap.isWideContinuation(y, startCol)) startCol - 1 else startCol
            while (x < endColExclusive) {
                val idx = y * cols + x
                val attr = CellAttr(
                    mode = snap.modes.getOrElse(idx) { 0 },
                    fg = snap.fg.getOrElse(idx) { COLOR_DEFAULT },
                    bg = snap.bg.getOrElse(idx) { COLOR_DEFAULT },
                )
                val grapheme = snap.graphemes?.getOrElse(idx) { "" } ?: ""
                val rune = snap.runes.getOrElse(idx) { 32 }
                val wide = snap.isWideContinuation(y, x + 1)

                val text = if (attr.mode and MODE_HIDDEN != 0) {
                    ""
                } else if (grapheme.isNotEmpty()) {
                    grapheme
                } else {
                    if (rune == 0) " " else String(Character.toChars(rune))
                }

                var fg = resolveColor(attr.fg, pal, isForeground = true)
                var bg = resolveColor(attr.bg, pal, isForeground = false)
                if (attr.mode and MODE_INVERSE != 0) {
                    val swapped = fg
                    fg = bg
                    bg = swapped
                }
                if (attr.mode and MODE_FAINT != 0) {
                    fg = applyFaint(fg)
                }
                val selected = selection?.contains(y, x) == true ||
                    (wide && selection?.contains(y, x + 1) == true)
                if (selected) {
                    fg = androidx.compose.ui.graphics.Color.Black
                    bg = androidx.compose.ui.graphics.Color.White
                }

                val left = x * cellW
                val top = y * cellH
                bgPaint.color = bg.toArgb()
                val paintedCells = if (wide) 2 else 1
                canvas.drawRect(left, top, left + cellW * paintedCells, top + cellH, bgPaint)

                if (text.isNotEmpty()) {
                    val paint = resolvePaint(attr.mode)
                    paint.color = fg.toArgb()
                    if (grapheme.isNotEmpty() || rune > 0x7e) {
                        drawUnicodeGlyph(canvas, text, paint, left, top, cellW * paintedCells)
                    } else {
                        canvas.drawText(text, left, top + baseline, paint)
                    }
                }

                if (attr.mode and MODE_UNDERLINE != 0 || linkAt(y, x) != null) {
                    linePaint.color = fg.toArgb()
                    val yLine = top + underlineY
                    canvas.drawLine(left, yLine, left + cellW, yLine, linePaint)
                }

                x += paintedCells
            }
            y += 1
        }

        if (snap.cursorVisible) {
            val cx = snap.cursorX.coerceIn(0, cols - 1)
            val cy = snap.cursorY.coerceIn(0, rows - 1)
            val screenX = (cx * scaledW) - effectiveOffsetX
            val screenY = (cy * scaledH) - effectiveOffsetY
            if (screenX + scaledW > 0f && screenY + scaledH > 0f && screenX < width && screenY < viewportHeightPx) {
                val left = cx * cellW
                val top = cy * cellH
                val fill = pal.cursor.copy(alpha = 0.35f).toArgb()
                bgPaint.color = fill
                canvas.drawRect(left, top, left + cellW, top + cellH, bgPaint)
                linePaint.color = pal.cursor.toArgb()
                canvas.drawRect(left, top, left + cellW, top + cellH, linePaint)
            }
        }

        canvas.restore()

        // Paint in screen pixels: zoom must not thicken the history/live divider.
        // Snap inward so a fractional row boundary never paints over live cells.
        val historyBottomPx = scrollbackOffsetRows * scaledH - effectiveOffsetY
        if (scrollbackOffsetRows in 1 until rows && historyBottomPx >= 1f && historyBottomPx <= viewportHeightPx) {
            val top = floor(historyBottomPx) - 1f
            bgPaint.color = ColorUtils.blendARGB(pal.defaultBg.toArgb(), pal.defaultFg.toArgb(), 0.65f)
            // Eight-pixel dashes and four-pixel gaps stay fixed while zooming/panning.
            for (left in 0 until width step 12) {
                canvas.drawRect(left.toFloat(), top, minOf(left + 8, width).toFloat(), top + 1f, bgPaint)
            }
        }
        for (handle in selectionHandleLayouts()) selectionHandles.draw(canvas, handle)
    }

    private data class GlyphKey(val text: String, val paint: TextPaint)

    private fun drawUnicodeGlyph(canvas: Canvas, text: String, paint: TextPaint, left: Float, top: Float, width: Float) {
        val key = GlyphKey(text, paint)
        val ink = glyphBounds.get(key) ?: Rect().also {
            paint.getTextBounds(text, 0, text.length, it)
            glyphBounds.put(key, it)
        }
        // Fallback fonts can paint wider or taller than the monospace grid.
        // Fit the complete ink while keeping the cell span assigned by the host.
        if (ink.isEmpty || (ink.left >= 0 && ink.right <= width &&
                baseline + ink.top >= 0 && baseline + ink.bottom <= cellHeight)) {
            canvas.drawText(text, left, top + baseline, paint)
            return
        }

        val scale = minOf(1f, width / ink.width(), cellHeight / ink.height())
        val x = if (scale < 1f) {
            (width - ink.width() * scale) / 2f - ink.left * scale
        } else {
            0f.coerceIn(-ink.left.toFloat(), width - ink.right)
        }
        val y = max(-ink.top * scale, min(baseline, cellHeight - ink.bottom * scale))
        val checkpoint = canvas.save()
        canvas.translate(left + x, top + y)
        canvas.scale(scale, scale)
        canvas.drawText(text, 0f, 0f, paint)
        canvas.restoreToCount(checkpoint)
    }

    private fun resolvePaint(mode: Int): TextPaint {
        val bold = mode and MODE_BOLD != 0
        val italic = mode and MODE_ITALIC != 0
        return when {
            bold && italic -> paintBoldItalic
            bold -> paintBold
            italic -> paintItalic
            else -> paintNormal
        }
    }

    private fun updatePaints(sizeSp: Int) {
        val sizePx = spToPx(sizeSp.toFloat())
        updatePaintsPx(sizePx)
    }

    private fun updatePaintsPx(sizePx: Float) {
        glyphBounds.evictAll()
        val minPx = spToPx(minFontSizeSp.toFloat())
        val maxPx = spToPx(MaxTerminalRenderFontSizeSp.toFloat())
        val clamped = sizePx.coerceIn(minPx, maxPx)
        val regular = ResourcesCompat.getFont(context, R.font.jetbrains_mono_regular)
        val bold = ResourcesCompat.getFont(context, R.font.jetbrains_mono_bold) ?: regular
        val italic = ResourcesCompat.getFont(context, R.font.jetbrains_mono_italic) ?: regular
        val boldItalic = ResourcesCompat.getFont(context, R.font.jetbrains_mono_bold_italic) ?: bold ?: italic

        paintNormal = TextPaint(Paint.ANTI_ALIAS_FLAG).apply {
            textSize = clamped
            textScaleX = 1f
            typeface = regular
        }
        paintBold = TextPaint(Paint.ANTI_ALIAS_FLAG).apply {
            textSize = clamped
            textScaleX = 1f
            typeface = bold ?: regular
        }
        paintItalic = TextPaint(Paint.ANTI_ALIAS_FLAG).apply {
            textSize = clamped
            textScaleX = 1f
            typeface = italic ?: regular
        }
        paintBoldItalic = TextPaint(Paint.ANTI_ALIAS_FLAG).apply {
            textSize = clamped
            textScaleX = 1f
            typeface = boldItalic ?: bold ?: italic ?: regular
        }

        updateCellMetrics()
    }

    private fun updateLayout() {
        val widthPx = width
        val heightPx = effectiveViewportHeightPx()
        if (widthPx <= 0 || heightPx <= 0) {
            lastViewportHeightPx = heightPx
            updateViewSize(0, 0)
            return
        }
        var minSp = minFontSizeSp
        if (fitToViewWidth && hostCols > 0) {
            minSp = 1
        }
        minFontSizeSp = minSp
        var desiredSp = baseFontSizeSp
        if (desiredSp <= 0) {
            desiredSp = minFontSizeSp
        }
        val baseSp = desiredSp.coerceAtLeast(minFontSizeSp)
        updatePaints(baseSp)

        val baseCellWidth = cellWidth
        val baseCellHeight = cellHeight
        if (baseCellWidth <= 0f || baseCellHeight <= 0f) {
            updateViewSize(0, 0)
            return
        }

        var scaleX = zoomFactor
        var scaleY = zoomFactor
        if (fitToViewWidth && hostCols > 0 && hostRows > 0) {
            val widthScale = widthPx.toFloat() / (hostCols.toFloat() * baseCellWidth)
            val fitScale = if (imeVisible) {
                widthScale
            } else {
                val heightScale = heightPx.toFloat() / (hostRows.toFloat() * baseCellHeight)
                minOf(widthScale, heightScale)
            }
            val effectiveScale = TerminalViewportPolicy.effectiveRenderScale(
                zoomFactor = zoomFactor,
                fitScale = fitScale,
            )
            scaleX = effectiveScale
            scaleY = effectiveScale
        }
        renderScaleX = scaleX
        renderScaleY = scaleY
        scaledCellWidth = baseCellWidth * renderScaleX
        scaledCellHeight = baseCellHeight * renderScaleY

        val nextCols = if (fitToViewWidth && hostCols > 0) {
            hostCols
        } else {
            floor(widthPx / scaledCellWidth).toInt().coerceAtLeast(0)
        }
        val nextRows = floor(heightPx / scaledCellHeight).toInt().coerceAtLeast(0)
        updateViewSize(nextCols, nextRows)
        val snap = snapshot
        if (
            snap != null &&
            lastViewportHeightPx > 0 &&
            (
                lastViewportHeightPx != heightPx ||
                    abs(lastScaledCellHeightPx - scaledCellHeight) > 0.001f
                )
        ) {
            val restoredState = restoredViewportState.takeIf { restoredViewportFrameSeq == frameSeq }
            cameraOffsetYPx = if (restoredState != null) {
                if (restoredState.mode == TerminalViewportMode.LiveBottom) {
                    TerminalViewportPolicy.bottomAlignedCameraOffsetY(
                        totalRows = snap.rows,
                        scaledCellHeightPx = scaledCellHeight,
                        viewportHeightPx = heightPx,
                    )
                } else {
                    TerminalViewportPolicy.restoreCameraOffsetY(
                        savedCameraOffsetYPx = restoredState.cameraOffsetYPx,
                        savedViewportHeightPx = restoredState.viewportHeightPx,
                        savedScaledCellHeightPx = restoredState.scaledCellHeightPx,
                        savedTotalRows = restoredState.totalRows,
                        nextViewportHeightPx = heightPx,
                        nextScaledCellHeightPx = scaledCellHeight,
                        nextTotalRows = snap.rows,
                    )
                }
            } else {
                when (cameraMode) {
                    TerminalViewportMode.LiveBottom -> {
                        TerminalViewportPolicy.bottomAlignedCameraOffsetY(
                            totalRows = snap.rows,
                            scaledCellHeightPx = scaledCellHeight,
                            viewportHeightPx = heightPx,
                        )
                    }
                    TerminalViewportMode.Manual,
                    TerminalViewportMode.CursorFollow -> {
                        TerminalViewportPolicy.preserveBottomAnchorOnViewportChange(
                            cameraOffsetYPx = cameraOffsetYPx,
                            previousViewportHeightPx = lastViewportHeightPx,
                            previousScaledCellHeightPx = lastScaledCellHeightPx,
                            nextViewportHeightPx = heightPx,
                            nextScaledCellHeightPx = scaledCellHeight,
                            totalRows = snap.rows,
                        )
                    }
                }
            }
            scrollRemainderY = 0f
        }
        lastViewportHeightPx = heightPx
        lastScaledCellHeightPx = scaledCellHeight
        clampCameraOffsets(resetScrollRemainder = true)
    }

    private fun updateViewSize(cols: Int, rows: Int) {
        if (viewCols == cols && viewRows == rows) return
        viewCols = cols
        viewRows = rows
        onViewSizeChanged?.invoke(cols, rows)
    }

    private fun resetPan() {
        pendingViewportState = null
        restoredViewportState = null
        restoredViewportFrameSeq = Long.MIN_VALUE
        cameraMode = TerminalViewportMode.LiveBottom
        cursorFollowReturnMode = TerminalViewportMode.LiveBottom
        cameraOffsetXPx = 0f
        preferredCameraOffsetXPx = 0f
        cameraOffsetYPx = 0f
        scrollRemainderY = 0f
        pendingLiveReentryRows = 0
        pendingScrollbackEntryRows = 0
        pendingScrollbackEntryYPx = 0f
        suppressCursorFollowForScrollbackReentry = false
    }

    private fun applyPanDelta(dx: Float, dy: Float) {
        if (scaledCellWidth <= 0f || scaledCellHeight <= 0f) return
        val snap = snapshot ?: return
        val viewportHeightPx = effectiveViewportHeightPx()
        restoredViewportState = null
        restoredViewportFrameSeq = Long.MIN_VALUE
        cameraMode = TerminalViewportMode.Manual
        cursorFollowReturnMode = TerminalViewportMode.Manual
        val maxOffsetXPx = max(0f, (snap.cols * scaledCellWidth) - width.toFloat())
        val maxOffsetYPx = max(0f, (snap.rows * scaledCellHeight) - viewportHeightPx.toFloat())
        val attemptedX = cameraOffsetXPx - dx
        val attemptedY = cameraOffsetYPx - dy
        var overflowY = 0f
        if (attemptedY < 0f) {
            overflowY = attemptedY
        } else if (attemptedY > maxOffsetYPx) {
            overflowY = attemptedY - maxOffsetYPx
        }
        val nextX = attemptedX.coerceIn(0f, maxOffsetXPx)
        val nextY = attemptedY.coerceIn(0f, maxOffsetYPx)
        if (nextX == cameraOffsetXPx && nextY == cameraOffsetYPx && overflowY == 0f) return
        cameraOffsetXPx = nextX
        preferredCameraOffsetXPx = nextX
        cameraOffsetYPx = nextY
        if (dy < 0f) {
            reducePendingScrollbackEntry(-dy)
        }
        maybeAutoReenterLiveView()
        dispatchScrollbackFromPanOverflow(overflowY)
        invalidate()
    }

    private fun clampCameraOffsets(resetScrollRemainder: Boolean) {
        val snap = snapshot ?: return
        if (scaledCellWidth <= 0f || scaledCellHeight <= 0f) return
        val cols = snap.cols
        val rows = snap.rows
        if (cols <= 0 || rows <= 0) return
        val viewportHeightPx = effectiveViewportHeightPx()
        val maxOffsetXPx = max(0f, (cols * scaledCellWidth) - width.toFloat())
        val maxOffsetYPx = max(0f, (rows * scaledCellHeight) - viewportHeightPx.toFloat())
        val nextX = cameraOffsetXPx.coerceIn(0f, maxOffsetXPx)
        val nextY = cameraOffsetYPx.coerceIn(0f, maxOffsetYPx)
        if (nextX != cameraOffsetXPx || nextY != cameraOffsetYPx) {
            cameraOffsetXPx = nextX
            cameraOffsetYPx = nextY
        }
        preferredCameraOffsetXPx = preferredCameraOffsetXPx.coerceIn(0f, maxOffsetXPx)
        if (resetScrollRemainder) {
            scrollRemainderY = 0f
        }
    }

    private fun normalizeZoom(value: Float): Float {
        return value.coerceIn(MinTerminalZoom, MaxTerminalZoom)
    }

    private fun effectiveViewportHeightPx(): Int {
        val viewHeight = height
        if (viewHeight <= 0) return 0
        val insets = rootWindowInsets ?: return if (!isAttachedToWindow && hasBeenAttachedToWindow) {
            lastViewportHeightPx.takeIf { it > 0 } ?: viewHeight
        } else {
            viewHeight
        }
        val compatInsets = WindowInsetsCompat.toWindowInsetsCompat(insets, this)
        val imeBottom = compatInsets.getInsets(WindowInsetsCompat.Type.ime()).bottom
        val navigationBottom = compatInsets.getInsets(WindowInsetsCompat.Type.navigationBars()).bottom
        val bottomInset = max(imeBottom, navigationBottom)
        if (bottomInset <= 0) return viewHeight
        val root = rootView ?: return viewHeight
        val rootHeight = root.height
        if (rootHeight <= 0) return viewHeight
        val rootLocation = IntArray(2)
        val viewLocation = IntArray(2)
        root.getLocationInWindow(rootLocation)
        getLocationInWindow(viewLocation)
        val visibleBottomInWindow = rootLocation[1] + rootHeight - bottomInset
        val visibleHeight = visibleBottomInWindow - viewLocation[1]
        return visibleHeight.coerceIn(0, viewHeight)
    }

    private fun maybeAutoReenterLiveView() {
        if (selectionMode && selection != null) return
        if (scrollbackOffsetRows <= 0 || scaledCellHeight <= 0f) return
        pendingScrollbackEntryRows = 0
        pendingScrollbackEntryYPx = 0f
        if (pendingLiveReentryRows > 0) return
        val rowsToExit = TerminalViewportPolicy.scrollbackRowsToExitForLiveReentry(
            scrollbackOffsetRows = scrollbackOffsetRows,
            cameraOffsetYPx = cameraOffsetYPx,
            scaledCellHeightPx = scaledCellHeight,
        )
        if (rowsToExit <= 0) return
        pendingLiveReentryRows += rowsToExit
        onScrollback?.invoke(-rowsToExit)
    }

    private fun applyScrollbackOffsetChange(previousOffsetRows: Int, nextOffsetRows: Int) {
        val addedRows = (nextOffsetRows - previousOffsetRows).coerceAtLeast(0)
        if (addedRows > 0) {
            cameraMode = TerminalViewportMode.Manual
            cursorFollowReturnMode = TerminalViewportMode.Manual
            applyPendingScrollbackEntry(addedRows)
            return
        }
        applyPendingLiveReentry(previousOffsetRows = previousOffsetRows, nextOffsetRows = nextOffsetRows)
    }

    private fun reducePendingScrollbackEntry(deltaYPx: Float) {
        if (deltaYPx <= 0f || pendingScrollbackEntryYPx <= 0f || scaledCellHeight <= 0f) return
        pendingScrollbackEntryYPx = (pendingScrollbackEntryYPx - deltaYPx).coerceAtLeast(0f)
        pendingScrollbackEntryRows = if (pendingScrollbackEntryYPx > 0f) {
            ceil(pendingScrollbackEntryYPx / scaledCellHeight).toInt().coerceAtLeast(1)
        } else {
            0
        }
    }

    private fun applyPendingScrollbackEntry(addedRows: Int) {
        if (scaledCellHeight <= 0f) {
            pendingScrollbackEntryRows = 0
            pendingScrollbackEntryYPx = 0f
            return
        }
        val addedPx = addedRows * scaledCellHeight
        val pendingRowsToApply = min(addedRows, pendingScrollbackEntryRows)
        val pendingPxToApply = min(pendingScrollbackEntryYPx, pendingRowsToApply * scaledCellHeight)
        cameraOffsetYPx += addedPx - pendingPxToApply
        pendingScrollbackEntryRows = (pendingScrollbackEntryRows - pendingRowsToApply).coerceAtLeast(0)
        pendingScrollbackEntryYPx = (pendingScrollbackEntryYPx - pendingPxToApply).coerceAtLeast(0f)
        if (pendingScrollbackEntryRows == 0) {
            pendingScrollbackEntryYPx = 0f
        }
        scrollRemainderY = 0f
    }

    private fun applyPendingLiveReentry(previousOffsetRows: Int, nextOffsetRows: Int) {
        if (pendingLiveReentryRows <= 0) return
        val consumedRows = (previousOffsetRows - nextOffsetRows).coerceAtLeast(0)
        if (consumedRows <= 0) {
            pendingLiveReentryRows = 0
            return
        }
        val rowsToApply = min(pendingLiveReentryRows, consumedRows)
        if (scaledCellHeight > 0f) {
            cameraOffsetYPx = (cameraOffsetYPx - (rowsToApply * scaledCellHeight)).coerceAtLeast(0f)
        }
        pendingLiveReentryRows = (pendingLiveReentryRows - rowsToApply).coerceAtLeast(0)
        suppressCursorFollowForScrollbackReentry = true
        scrollRemainderY = 0f
    }

    private fun dispatchScrollbackFromPanOverflow(overflowYPx: Float) {
        if (overflowYPx == 0f || scaledCellHeight <= 0f) return
        if (overflowYPx < 0f) {
            pendingScrollbackEntryYPx += -overflowYPx
            val requiredRows = ceil(pendingScrollbackEntryYPx / scaledCellHeight).toInt().coerceAtLeast(1)
            val deltaRows = (requiredRows - pendingScrollbackEntryRows).coerceAtLeast(0)
            if (deltaRows == 0) return
            pendingScrollbackEntryRows += deltaRows
            onScrollback?.invoke(deltaRows)
            return
        }
        // Keep loaded rows while selected text may lie above the viewport.
        if (scrollbackOffsetRows <= 0 || (selectionMode && selection != null)) return
        scrollRemainderY += -overflowYPx
        val deltaRows = (scrollRemainderY / scaledCellHeight).toInt()
        if (deltaRows == 0) return
        scrollRemainderY -= deltaRows * scaledCellHeight
        onScrollback?.invoke(deltaRows)
    }

    private fun spToPx(value: Float): Float {
        return TypedValue.applyDimension(
            TypedValue.COMPLEX_UNIT_SP,
            value,
            resources.displayMetrics,
        )
    }

    private fun updateCellMetrics() {
        val metrics = paintNormal.fontMetrics
        cellHeight = metrics.descent - metrics.ascent
        baseline = -metrics.ascent
        cellWidth = max(1f, paintNormal.measureText("M"))
    }

    private data class CellAttr(
        val mode: Int,
        val fg: Int,
        val bg: Int,
    )

    private companion object {
        const val zoomEpsilon = 0.001f
    }
}
