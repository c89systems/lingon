package systems.pkt.lingon.data.relay

import com.google.protobuf.ByteString
import java.io.IOException
import java.util.UUID
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.yield
import systems.pkt.lingon.protocol.Clipboard

data class ClipboardImage(val mime: String, val data: ByteArray)

/** The same bounded, acknowledged clipboard protocol used by terminal attach. */
internal class ClipboardImageTransfer(private val acknowledgementTimeoutMs: Long = 15_000L) {
    private data class Pending(val id: String, val replies: Channel<Clipboard>, var cancelled: CancellationException? = null)
    private var pending: Pending? = null

    val isActive: Boolean get() = pending != null

    fun receive(reply: Clipboard) {
        val active = pending ?: return
        if (reply.transferId != active.id || !reply.data.isEmpty) return
        if (active.replies.trySend(reply).isFailure) {
            active.replies.close(IOException("Unexpected image paste acknowledgements"))
        }
    }

    fun cancel(reason: String) {
        pending?.let {
            it.cancelled = CancellationException(reason)
            it.replies.close(it.cancelled)
        }
    }

    suspend fun send(image: ClipboardImage, send: (Clipboard) -> Boolean, onProgress: (Int) -> Unit = {}) {
        require(image.mime == "image/png" || image.mime == "image/jpeg") { "Image must be PNG or JPEG" }
        require(image.data.isNotEmpty() && image.data.size <= MaxBytes) { "Image must be between 1 byte and 32 MiB" }
        check(pending == null) { "An image paste is already in progress" }
        val active = Pending(UUID.randomUUID().toString().replace("-", ""), Channel(2))
        pending = active
        suspend fun awaitReply(offset: Int, completed: Boolean) {
            val reply = withTimeout(acknowledgementTimeoutMs) { active.replies.receive() }
            if (reply.error.isNotEmpty()) throw IOException(reply.error)
            if (reply.completed != completed || (!completed && reply.offset != offset)) {
                throw IOException("Invalid image paste acknowledgement")
            }
        }
        try {
            var offset = 0
            while (offset < image.data.size) {
                currentCoroutineContext().ensureActive()
                active.cancelled?.let { throw it }
                val size = minOf(ChunkBytes, image.data.size - offset)
                val chunk = Clipboard.newBuilder()
                    .setTransferId(active.id).setMime(image.mime).setTotal(image.data.size).setOffset(offset)
                    .setData(ByteString.copyFrom(image.data, offset, size)).build()
                if (!send(chunk)) throw IOException("Image connection closed")
                offset += size
                if (offset < image.data.size && offset % WindowBytes == 0) {
                    awaitReply(offset, false)
                    onProgress((offset.toLong() * 100 / image.data.size).toInt())
                }
                yield()
            }
            awaitReply(image.data.size, true)
            onProgress(100)
        } finally {
            // Always address the original socket/transfer. A late cancellation
            // must never clear a newer image or a different session's clipboard.
            runCatching { send(Clipboard.newBuilder().setTransferId(active.id).setCancel(true).build()) }
            active.replies.close()
            if (pending === active) pending = null
        }
    }

    companion object {
        const val MaxBytes = 32 * 1024 * 1024
        const val ChunkBytes = 64 * 1024
        const val WindowBytes = 1024 * 1024
    }
}
