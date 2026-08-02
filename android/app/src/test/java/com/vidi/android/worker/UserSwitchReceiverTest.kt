package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Test

class UserSwitchReceiverTest {
    @Test
    fun lifetimeFilterContainsOnlyFullUserTransitionActions() {
        assertEquals(
            setOf(
                "android.intent.action.USER_BACKGROUND",
                "android.intent.action.USER_FOREGROUND",
            ),
            userSwitchIntentActions(),
        )
    }
}
