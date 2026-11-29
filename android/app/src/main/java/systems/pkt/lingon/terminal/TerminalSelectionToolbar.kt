package systems.pkt.lingon.terminal

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Intent
import android.graphics.Rect
import android.view.ActionMode
import android.view.Menu
import android.view.MenuItem
import android.view.View
import systems.pkt.lingon.R

internal class TerminalSelectionToolbar(
    private val view: View,
    private val selectedText: () -> String?,
    private val selectAll: () -> Unit,
) {
    private val clipboard get() = view.context.getSystemService(ClipboardManager::class.java)
    private var actionMode: ActionMode? = null
    var onPaste: ((String) -> Unit)? = null
        set(value) {
            val availabilityChanged = (field == null) != (value == null)
            field = value
            if (availabilityChanged) actionMode?.invalidate()
        }

    fun copy() {
        val text = selectedText()?.takeIf { it.isNotEmpty() } ?: return
        clipboard?.setPrimaryClip(ClipData.newPlainText("Lingon terminal", text))
    }

    fun dismiss() {
        actionMode?.finish()
    }

    fun show(anchor: Rect): Boolean {
        dismiss()
        actionMode = view.startActionMode(object : ActionMode.Callback2() {
            override fun onCreateActionMode(mode: ActionMode, menu: Menu): Boolean {
                menu.add(Menu.NONE, android.R.id.copy, 0, android.R.string.copy)
                    .setShowAsAction(MenuItem.SHOW_AS_ACTION_IF_ROOM)
                menu.add(Menu.NONE, android.R.id.paste, 1, android.R.string.paste)
                    .setShowAsAction(MenuItem.SHOW_AS_ACTION_IF_ROOM)
                menu.add(Menu.NONE, android.R.id.selectAll, 2, android.R.string.selectAll)
                    .setShowAsAction(MenuItem.SHOW_AS_ACTION_IF_ROOM)
                menu.add(Menu.NONE, android.R.id.shareText, 3, R.string.terminal_share_selection)
                    .setShowAsAction(MenuItem.SHOW_AS_ACTION_IF_ROOM)
                return true
            }

            override fun onPrepareActionMode(mode: ActionMode, menu: Menu): Boolean {
                val hasText = !selectedText().isNullOrEmpty()
                menu.findItem(android.R.id.copy).isVisible = hasText
                menu.findItem(android.R.id.shareText).isVisible = hasText
                menu.findItem(android.R.id.paste).isVisible = onPaste != null && clipboard?.hasPrimaryClip() == true
                return true
            }

            override fun onActionItemClicked(mode: ActionMode, item: MenuItem): Boolean {
                when (item.itemId) {
                    android.R.id.copy -> copy()
                    android.R.id.paste -> {
                        val text = clipboard?.primaryClip?.takeIf { it.itemCount > 0 }
                            ?.getItemAt(0)?.coerceToText(view.context)?.toString()
                        if (!text.isNullOrEmpty()) onPaste?.invoke(text)
                    }
                    android.R.id.selectAll -> {
                        selectAll()
                        mode.invalidate()
                        return true
                    }
                    android.R.id.shareText -> {
                        val text = selectedText()?.takeIf { it.isNotEmpty() } ?: return false
                        val intent = Intent(Intent.ACTION_SEND).apply {
                            type = "text/plain"
                            putExtra(Intent.EXTRA_TEXT, text)
                        }
                        view.context.startActivity(Intent.createChooser(intent, null))
                    }
                    else -> return false
                }
                mode.finish()
                return true
            }

            override fun onDestroyActionMode(mode: ActionMode) {
                if (actionMode === mode) actionMode = null
            }

            override fun onGetContentRect(mode: ActionMode, view: View, outRect: Rect) {
                outRect.set(anchor)
            }
        }, ActionMode.TYPE_FLOATING)
        return actionMode != null
    }
}
