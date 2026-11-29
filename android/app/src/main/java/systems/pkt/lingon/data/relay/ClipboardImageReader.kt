package systems.pkt.lingon.data.relay

import android.content.ContentResolver
import android.graphics.BitmapFactory
import android.net.Uri
import java.io.ByteArrayOutputStream
import java.io.IOException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive

internal suspend fun readClipboardImage(resolver: ContentResolver, uri: Uri): ClipboardImage {
    val data = resolver.openInputStream(uri)?.use { input ->
        val output = ByteArrayOutputStream()
        val buffer = ByteArray(16 * 1024)
        while (true) {
            currentCoroutineContext().ensureActive()
            val count = input.read(buffer)
            if (count < 0) break
            if (output.size() + count > ClipboardImageTransfer.MaxBytes) throw IOException("Image exceeds 32 MiB")
            output.write(buffer, 0, count)
        }
        output.toByteArray()
    } ?: throw IOException("Unable to read selected image")
    if (data.isEmpty()) throw IOException("Selected image is empty")
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(data, 0, data.size, bounds)
    val mime = bounds.outMimeType
    if (mime != "image/png" && mime != "image/jpeg") throw IOException("Select a PNG or JPEG image")
    if (bounds.outWidth <= 0 || bounds.outHeight <= 0) throw IOException("Invalid image")
    if (bounds.outWidth > 32768 || bounds.outHeight > 32768 || bounds.outWidth.toLong() * bounds.outHeight > 32L * 1024 * 1024) {
        throw IOException("Image exceeds the decoded size limit")
    }
    return ClipboardImage(mime, data)
}
