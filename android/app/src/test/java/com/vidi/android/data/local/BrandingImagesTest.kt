package com.vidi.android.data.local

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import com.vidi.android.data.api.CheckinResponseData
import com.vidi.android.data.api.TeacherBranding
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class BrandingImagesTest {
    private val home = "https://res.cloudinary.com/demo/image/upload/vidi/branding/home.jpg"
    private val lock = "https://res.cloudinary.com/demo/image/upload/vidi/branding/lock.jpg"
    private val block = "https://res.cloudinary.com/demo/image/upload/vidi/branding/block.jpg"

    @Test
    fun `only https images replace the bundled artwork`() {
        assertEquals(home, BrandingImages.displayableUrl(" $home "))
        assertNull(BrandingImages.displayableUrl(null))
        assertNull(BrandingImages.displayableUrl(""))
        assertNull(BrandingImages.displayableUrl("http://example.test/home.jpg"))
        assertNull(BrandingImages.displayableUrl("file:///sdcard/home.jpg"))
        assertNull(BrandingImages.displayableUrl("https:///no-host.jpg"))
        assertNull(BrandingImages.displayableUrl("not a url"))
    }

    @Test
    fun `prefetch covers every usable image once`() {
        val branding = TeacherBranding(home_image_url = home, lock_image_url = home, app_block_image_url = "http://x.test/a.jpg")

        assertEquals(listOf(home), BrandingImages.urls(branding))
        assertEquals(listOf(home, lock, block), BrandingImages.urls(TeacherBranding(home, lock, block)))
    }

    @Test
    fun `check-in branding is optional for older servers`() {
        val json = Json { ignoreUnknownKeys = true }

        assertNull(json.decodeFromString<CheckinResponseData>("{}").branding)
        val decoded = json.decodeFromString<CheckinResponseData>(
            """{"branding":{"home_image_url":"$home","lock_image_url":null,"app_block_image_url":"$block"}}""",
        )
        assertEquals(TeacherBranding(home, null, block), decoded.branding)
        assertEquals(
            "umit_yilmaz",
            json.decodeFromString<CheckinResponseData>("""{"branding":{"launcher_icon":"umit_yilmaz"}}""")
                .branding?.launcher_icon,
        )
    }

    @Test
    fun `saved branding replaces images and a cleared image restores the bundled one`() = runBlocking {
        val store = DeviceStore(BrandingPreferencesDataStore())

        store.saveBranding(TeacherBranding(home_image_url = home, app_block_image_url = block))
        assertEquals(home, store.homeImageUrlFlow.first())
        assertEquals(block, store.appBlockImageUrlFlow.first())

        store.saveBranding(TeacherBranding(home_image_url = home))
        assertEquals(home, store.homeImageUrlFlow.first())
        assertNull(store.appBlockImageUrlFlow.first())

        store.saveBranding(TeacherBranding(home_image_url = "http://insecure.test/home.jpg"))
        assertNull(store.homeImageUrlFlow.first())
    }

    @Test
    fun `unenrollment removes the teacher's images`() = runBlocking {
        val store = DeviceStore(BrandingPreferencesDataStore())
        store.saveBranding(TeacherBranding(home_image_url = home, app_block_image_url = block))

        store.clear()

        assertNull(store.homeImageUrlFlow.first())
        assertNull(store.appBlockImageUrlFlow.first())
    }
}

private class BrandingPreferencesDataStore : DataStore<Preferences> {
    private val mutex = Mutex()
    private val state = MutableStateFlow<Preferences>(emptyPreferences())

    override val data: Flow<Preferences> = state

    override suspend fun updateData(transform: suspend (Preferences) -> Preferences): Preferences =
        mutex.withLock {
            val updated = transform(state.value)
            state.value = updated
            updated
        }
}
