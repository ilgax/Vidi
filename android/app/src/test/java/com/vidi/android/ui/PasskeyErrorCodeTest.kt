package com.vidi.android.ui

import androidx.credentials.exceptions.GetCredentialCancellationException
import androidx.credentials.exceptions.GetCredentialInterruptedException
import androidx.credentials.exceptions.GetCredentialProviderConfigurationException
import androidx.credentials.exceptions.GetCredentialUnknownException
import androidx.credentials.exceptions.NoCredentialException
import androidx.credentials.exceptions.domerrors.NotAllowedError
import androidx.credentials.exceptions.domerrors.NotReadableError
import androidx.credentials.exceptions.domerrors.SecurityError
import androidx.credentials.exceptions.publickeycredential.GetPublicKeyCredentialDomException
import org.junit.Assert.*
import org.junit.Test

class PasskeyErrorCodeTest {
    @Test fun credentialManagerFailuresNeverLookLikeServiceOutages() {
        val generic = devErrorText(com.vidi.android.worker.DevControlException("developer_request_failed"))
        mapOf(
            GetCredentialCancellationException() to "passkey_cancelled",
            NoCredentialException() to "no_compatible_credential",
            GetCredentialInterruptedException() to "passkey_interrupted",
            GetCredentialProviderConfigurationException() to "passkey_provider_unavailable",
            GetPublicKeyCredentialDomException(NotAllowedError()) to "passkey_not_allowed",
            GetPublicKeyCredentialDomException(SecurityError()) to "rp_app_association_unavailable",
            GetPublicKeyCredentialDomException(NotReadableError()) to "passkey_failed",
            GetCredentialUnknownException() to "passkey_failed",
        ).forEach { (failure, code) ->
            assertEquals(code, passkeyErrorCode(failure))
            assertNotEquals(generic, devErrorText(com.vidi.android.worker.DevControlException(code)))
        }
    }

    @Test fun failureDetailIsShownToDevelopers() {
        val failure = GetPublicKeyCredentialDomException(NotReadableError(), "Key communication failed")
        val detail = passkeyErrorDetail(failure)
        assertTrue(detail, detail.contains(NotReadableError().type))
        assertTrue(detail, detail.contains("Key communication failed"))
        val text = devErrorText(com.vidi.android.worker.DevControlException("passkey_failed", detail))
        assertTrue(text.startsWith("The security key or passkey request failed."))
        assertTrue(text.endsWith("Details: $detail"))
        assertFalse(devErrorText(com.vidi.android.worker.DevControlException("passkey_failed")).contains("Details"))
        assertTrue(devErrorText(java.io.IOException("timeout")).endsWith("Details: IOException: timeout"))
    }
}
