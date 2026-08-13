import Foundation
import Security

protocol NativeCredentialStoring: Sendable {
    func read() throws -> String?
    func save(_ credential: String) throws
    func delete() throws
}

enum NativeCredentialStoreError: LocalizedError {
    case keychain(OSStatus)
    case invalidStoredValue

    var errorDescription: String? {
        switch self {
        case .keychain(let status): return "Keychain operation failed with status \(status)."
        case .invalidStoredValue: return "Keychain returned an invalid credential value."
        }
    }
}

struct KeychainNativeCredentialStore: NativeCredentialStoring {
    private let service = "com.vidi.native-enforcement"
    private let account = "native-api-credential"

    func read() throws -> String? {
        var query = baseQuery
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess else { throw NativeCredentialStoreError.keychain(status) }
        guard let data = result as? Data, let value = String(data: data, encoding: .utf8) else {
            throw NativeCredentialStoreError.invalidStoredValue
        }
        return value
    }

    func save(_ credential: String) throws {
        try deleteIfPresent()
        var query = baseQuery
        query[kSecValueData as String] = Data(credential.utf8)
        query[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        let status = SecItemAdd(query as CFDictionary, nil)
        guard status == errSecSuccess else { throw NativeCredentialStoreError.keychain(status) }
    }

    func delete() throws { try deleteIfPresent() }

    private var baseQuery: [String: Any] {
        [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
    }

    private func deleteIfPresent() throws {
        let status = SecItemDelete(baseQuery as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else {
            throw NativeCredentialStoreError.keychain(status)
        }
    }
}
