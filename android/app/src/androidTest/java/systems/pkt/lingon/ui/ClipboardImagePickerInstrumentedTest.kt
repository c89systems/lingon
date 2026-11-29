package systems.pkt.lingon.ui

import android.content.Intent
import android.graphics.Bitmap
import android.net.Uri
import android.provider.MediaStore
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.io.RandomAccessFile
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import systems.pkt.lingon.data.relay.ClipboardImageTransfer
import systems.pkt.lingon.data.relay.readClipboardImage

@RunWith(AndroidJUnit4::class)
class ClipboardImagePickerInstrumentedTest {
    private val context get() = InstrumentationRegistry.getInstrumentation().targetContext

    @Test
    fun systemPickerOnlyRequestsPngAndJpeg() {
        val intent = ClipboardImagePicker().createIntent(context, PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly))
        assertEquals(MediaStore.ACTION_PICK_IMAGES, intent.action)
        assertEquals("image/*", intent.type)
        assertArrayEquals(arrayOf("image/png", "image/jpeg"), intent.getStringArrayExtra(Intent.EXTRA_MIME_TYPES))
        assertFalse(intent.getBooleanExtra(Intent.EXTRA_ALLOW_MULTIPLE, false))
    }

    @Test
    fun selectedImagesKeepOriginalPngAndJpegBytes() = runBlocking {
        val bitmap = Bitmap.createBitmap(17, 13, Bitmap.Config.ARGB_8888)
        bitmap.eraseColor(0xff40a0c0.toInt())
        try {
            for ((format, mime) in listOf(Bitmap.CompressFormat.PNG to "image/png", Bitmap.CompressFormat.JPEG to "image/jpeg")) {
                val encoded = ByteArrayOutputStream().also { assertTrue(bitmap.compress(format, 91, it)) }.toByteArray()
                val file = File.createTempFile("image-reader-", ".wrong-extension", context.cacheDir)
                try {
                    file.writeBytes(encoded)
                    val image = readClipboardImage(context.contentResolver, Uri.fromFile(file))
                    assertEquals(mime, image.mime)
                    assertArrayEquals(encoded, image.data)
                } finally { file.delete() }
            }
        } finally { bitmap.recycle() }
    }

    @Test
    fun malformedEmptyAndOversizedImagesAreRejected() = runBlocking {
        for (size in listOf(0L, 7L, ClipboardImageTransfer.MaxBytes.toLong() + 1)) {
            val file = File.createTempFile("invalid-image-", ".png", context.cacheDir)
            try {
                RandomAccessFile(file, "rw").use { it.setLength(size) }
                val error = runCatching { readClipboardImage(context.contentResolver, Uri.fromFile(file)) }.exceptionOrNull()
                assertTrue("image size $size was accepted: $error", error is IOException)
            } finally { file.delete() }
        }
    }

    @Test
    fun unsupportedFormatIsNotRelabeledAsPng() = runBlocking {
        val bitmap = Bitmap.createBitmap(2, 2, Bitmap.Config.ARGB_8888)
        val file = File.createTempFile("unsupported-image-", ".png", context.cacheDir)
        try {
            file.outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.WEBP_LOSSLESS, 100, it)) }
            assertTrue(runCatching { readClipboardImage(context.contentResolver, Uri.fromFile(file)) }.exceptionOrNull() is IOException)
        } finally { bitmap.recycle(); file.delete() }
    }
}
