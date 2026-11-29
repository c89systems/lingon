package systems.pkt.lingon.data.relay

import java.io.ByteArrayOutputStream
import java.io.IOException
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.TimeoutCancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.*
import org.junit.Test
import systems.pkt.lingon.protocol.Clipboard

@OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
class ClipboardImageTransferTest {
    @Test
    fun windowsWaitForProgressAndHostDeliveryAcknowledgements() = runTest {
        val transfer = ClipboardImageTransfer()
        val sent = mutableListOf<Clipboard>()
        val bytes = ByteArray(ClipboardImageTransfer.WindowBytes + ClipboardImageTransfer.ChunkBytes + 3) { (it % 251).toByte() }
        val progress = mutableListOf<Int>()
        val job = async { transfer.send(ClipboardImage("image/png", bytes), { sent.add(it); true }, progress::add) }
        runCurrent()
        assertEquals(16, sent.size)
        assertFalse(job.isCompleted)
        val id = sent.first().transferId
        assertTrue(id.matches(Regex("[a-f0-9]{32}")))
        transfer.receive(Clipboard.newBuilder().setTransferId("wrong-transfer").setOffset(ClipboardImageTransfer.WindowBytes).build())
        runCurrent()
        assertEquals(16, sent.size)
        transfer.receive(Clipboard.newBuilder().setTransferId(id).setOffset(ClipboardImageTransfer.WindowBytes).build())
        runCurrent()
        assertEquals(18, sent.size)
        assertFalse(job.isCompleted)
        transfer.receive(Clipboard.newBuilder().setTransferId(id).setCompleted(true).build())
        runCurrent()
        job.await()
        assertEquals(100, progress.last())
        val encoded = ByteArrayOutputStream()
        sent.filterNot { it.cancel }.forEach { chunk ->
            assertEquals(encoded.size(), chunk.offset)
            assertEquals(bytes.size, chunk.total)
            assertEquals("image/png", chunk.mime)
            assertTrue(chunk.source.isEmpty())
            assertTrue(chunk.data.size() <= ClipboardImageTransfer.ChunkBytes)
            encoded.write(chunk.data.toByteArray())
        }
        assertArrayEquals(bytes, encoded.toByteArray())
        assertTrue(sent.last().cancel)
        assertEquals(id, sent.last().transferId)
        assertFalse(transfer.isActive)
    }

    @Test
    fun jpegUsesOriginalBytesAndHostFailuresDoNotSucceed() = runTest {
        for (error in listOf("", "clipboard publication failed")) {
            val transfer = ClipboardImageTransfer()
            val bytes = byteArrayOf(-1, -40, -1, 12, 34, 56)
            val sent = mutableListOf<Clipboard>()
            val result = async {
                runCatching {
                    transfer.send(ClipboardImage("image/jpeg", bytes), { chunk ->
                        sent.add(chunk)
                        if (!chunk.cancel) {
                            transfer.receive(Clipboard.newBuilder().setTransferId(chunk.transferId).setCompleted(true).setError(error).build())
                        }
                        true
                    })
                }
            }
            runCurrent()
            assertEquals("image/jpeg", sent.first().mime)
            assertArrayEquals(bytes, sent.first().data.toByteArray())
            assertEquals(error.isEmpty(), result.await().isSuccess)
            if (error.isNotEmpty()) assertTrue(result.await().exceptionOrNull() is IOException)
            assertTrue(sent.last().cancel)
        }
    }

    @Test
    fun timeoutAndCancellationSendMatchingCancelWithoutAdvancingMoreWindows() = runTest {
        for (timeout in listOf(false, true)) {
            val transfer = ClipboardImageTransfer(1000L)
            val sent = mutableListOf<Clipboard>()
            val result = async {
                runCatching { transfer.send(ClipboardImage("image/png", ByteArray(2 * ClipboardImageTransfer.WindowBytes)), { sent.add(it); true }) }
            }
            runCurrent()
            assertEquals(16, sent.size)
            if (timeout) advanceTimeBy(1000L) else transfer.cancel("control revoked")
            runCurrent()
            val failure = result.await().exceptionOrNull()
            if (timeout) assertTrue(failure is TimeoutCancellationException) else assertTrue(failure is CancellationException)
            assertEquals(17, sent.size)
            assertTrue(sent.last().cancel)
            assertEquals(sent.first().transferId, sent.last().transferId)
            assertFalse(transfer.isActive)
        }
    }

    @Test
    fun rejectsMismatchedAcknowledgementsAndFailedSocketSends() = runTest {
        for (mode in listOf("wrong offset", "early completion", "socket closed")) {
            val transfer = ClipboardImageTransfer()
            val sent = mutableListOf<Clipboard>()
            val result = async {
                runCatching {
                    transfer.send(ClipboardImage("image/png", ByteArray(2 * ClipboardImageTransfer.WindowBytes)), { chunk ->
                        sent.add(chunk)
                        if (!chunk.cancel && chunk.offset + chunk.data.size() == ClipboardImageTransfer.WindowBytes) {
                            transfer.receive(Clipboard.newBuilder().setTransferId(chunk.transferId).setOffset(3).setCompleted(mode == "early completion").build())
                        }
                        mode != "socket closed"
                    })
                }
            }
            runCurrent()
            assertTrue(result.await().exceptionOrNull() is IOException)
            assertTrue(sent.last().cancel)
        }
    }

    @Test
    fun invalidImagesNeverStartATransfer() = runTest {
        for (image in listOf(ClipboardImage("image/gif", byteArrayOf(1)), ClipboardImage("image/png", byteArrayOf()), ClipboardImage("image/jpeg", ByteArray(ClipboardImageTransfer.MaxBytes + 1)))) {
            var frames = 0
            assertTrue(runCatching { ClipboardImageTransfer().send(image, { frames++; true }) }.exceptionOrNull() is IllegalArgumentException)
            assertEquals(0, frames)
        }
    }
}
