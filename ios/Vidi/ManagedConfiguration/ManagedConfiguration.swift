import Foundation

enum ManagedConfigurationError: LocalizedError {
    case missing(String)
    case invalid(String)

    var errorDescription: String? {
        switch self {
        case .missing(let field): return "Managed configuration is missing \(field)."
        case .invalid(let field): return "Managed configuration contains an invalid \(field)."
        }
    }
}

struct ManagedConfiguration: Sendable, Equatable {
    let deviceID: UUID
    let serverURL: URL
    let nativeCredential: String
}

enum ManagedConfigurationReader {
    static let managedConfigurationKey = "com.apple.configuration.managed"

    static func load(defaults: UserDefaults = .standard) throws -> ManagedConfiguration {
        guard let values = defaults.dictionary(forKey: managedConfigurationKey) else {
            throw ManagedConfigurationError.missing(managedConfigurationKey)
        }
        guard let deviceIDRaw = values["device_id"] as? String,
              let deviceID = UUID(uuidString: deviceIDRaw) else {
            throw ManagedConfigurationError.invalid("device_id")
        }
        guard let serverURLRaw = values["server_url"] as? String,
              let serverURL = URL(string: serverURLRaw),
              serverURL.scheme?.lowercased() == "https",
              serverURL.host != nil else {
            throw ManagedConfigurationError.invalid("server_url")
        }
        guard let credential = values["native_credential"] as? String,
              credential.count >= 32 else {
            throw ManagedConfigurationError.invalid("native_credential")
        }
        return ManagedConfiguration(deviceID: deviceID, serverURL: serverURL, nativeCredential: credential)
    }

    static func refreshCredential(in store: any NativeCredentialStoring, configuration: ManagedConfiguration) throws {
        if try store.read() != configuration.nativeCredential {
            try store.save(configuration.nativeCredential)
        }
    }
}
