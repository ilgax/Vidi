package com.vidi.android.ui

import java.io.File
import javax.xml.parsers.DocumentBuilderFactory
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.w3c.dom.Element

class LauncherIconsTest {
    private val teacher = "com.vidi.android.LauncherUmitYilmaz"

    @Test
    fun `branding keys pick a bundled icon and anything else keeps the Vidi icon`() {
        assertEquals(teacher, LauncherIcons.aliasFor("umit_yilmaz"))
        assertEquals(LauncherIcons.DEFAULT_ALIAS, LauncherIcons.aliasFor(null))
        assertEquals(LauncherIcons.DEFAULT_ALIAS, LauncherIcons.aliasFor("a_newer_release_only"))
    }

    @Test
    fun `switching enables the new icon before disabling the old one`() {
        val enabled = setOf(LauncherIcons.DEFAULT_ALIAS)

        val changes = LauncherIcons.changes(teacher) { it in enabled }

        assertEquals(listOf(teacher to true, LauncherIcons.DEFAULT_ALIAS to false), changes)
    }

    @Test
    fun `an icon already showing writes nothing`() {
        assertEquals(emptyList<Pair<String, Boolean>>(), LauncherIcons.changes(teacher) { it == teacher })
        assertEquals(
            emptyList<Pair<String, Boolean>>(),
            LauncherIcons.changes(LauncherIcons.DEFAULT_ALIAS) { it == LauncherIcons.DEFAULT_ALIAS },
        )
    }

    @Test
    fun `unenrolling restores the Vidi icon and repairs any extra entries`() {
        val enabled = setOf(teacher, LauncherIcons.DEFAULT_ALIAS)

        assertEquals(
            listOf(teacher to false),
            LauncherIcons.changes(LauncherIcons.DEFAULT_ALIAS) { it in enabled },
        )
        assertEquals(
            listOf(LauncherIcons.DEFAULT_ALIAS to true, teacher to false),
            LauncherIcons.changes(LauncherIcons.DEFAULT_ALIAS) { it == teacher },
        )
    }

    @Test
    fun `manifest declares exactly the launcher icons the app can pick`() {
        val manifest = DocumentBuilderFactory.newInstance().apply { isNamespaceAware = true }
            .newDocumentBuilder().parse(appFile("src/main/AndroidManifest.xml"))
        fun Element.android(name: String) = getAttributeNS(ANDROID, name)
        fun Element.isLauncher() = getElementsByTagName("category").let { categories ->
            (0 until categories.length).any {
                (categories.item(it) as Element).android("name") == "android.intent.category.LAUNCHER"
            }
        }
        val activities = manifest.getElementsByTagName("activity")
        val main = (0 until activities.length).map { activities.item(it) as Element }
            .single { it.android("name") == ".MainActivity" }
        assertFalse("MainActivity must launch only through an alias", main.isLauncher())

        val aliases = manifest.getElementsByTagName("activity-alias")
        val launchers = (0 until aliases.length).map { aliases.item(it) as Element }.filter { it.isLauncher() }
        val names = launchers.map { "com.vidi.android" + it.android("name") }
        assertEquals(LauncherIcons.allAliases.sorted(), names.sorted())

        for (alias in launchers) {
            val name = "com.vidi.android" + alias.android("name")
            assertEquals(".MainActivity", alias.android("targetActivity"))
            assertEquals("$name enabled", (name == LauncherIcons.DEFAULT_ALIAS).toString(), alias.android("enabled"))
            val icon = alias.android("icon").removePrefix("@mipmap/")
            assertTrue("$name icon $icon", appFile("src/main/res/mipmap-anydpi-v26/$icon.xml").isFile)
        }
    }

    private fun appFile(relativePath: String): File {
        var current = File(System.getProperty("user.dir") ?: ".").absoluteFile
        repeat(10) {
            File(current, "app/$relativePath").takeIf { it.isFile }?.let { return it }
            File(current, relativePath).takeIf { it.isFile }?.let { return it }
            current = current.parentFile ?: return@repeat
        }
        error("Cannot find $relativePath")
    }

    private companion object {
        const val ANDROID = "http://schemas.android.com/apk/res/android"
    }
}
