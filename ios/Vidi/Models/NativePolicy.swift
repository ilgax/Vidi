import Foundation

struct NativePolicy: Decodable, Sendable, Equatable {
    let revision: Int
    let platform: String
    let serverTime: Date
    let apps: [NativePolicyApp]

    enum CodingKeys: String, CodingKey {
        case revision, platform, apps
        case serverTime = "server_time"
    }

    func blockedBundleIdentifiers(at date: Date = .now) -> Set<String> {
        Set(apps.compactMap { app in
            guard app.alwaysBlock || (app.temporaryBlockUntil?.addingTimeInterval(0) ?? .distantPast) > date else {
                return nil
            }
            return app.identifier
        })
    }
}

struct NativePolicyApp: Decodable, Sendable, Equatable {
    let identifier: String
    let displayName: String?
    let alwaysBlock: Bool
    let temporaryBlockUntil: Date?

    enum CodingKeys: String, CodingKey {
        case identifier
        case displayName = "display_name"
        case alwaysBlock = "always_block"
        case temporaryBlockUntil = "temporary_block_until"
    }
}

struct NativeClientStatusReport: Encodable, Sendable {
    let clientVersion: String?
    let familyControlsStatus: FamilyControlsStatus
    let enforcementStatus: NativeEnforcementStatus
    let lastAppliedPolicyRevision: Int?
    let lastApplyResult: NativeApplyResult
    let errorCode: String?
    let apnsToken: String?
    let policySyncSucceeded: Bool

    enum CodingKeys: String, CodingKey {
        case clientVersion = "client_version"
        case familyControlsStatus = "family_controls_status"
        case enforcementStatus = "enforcement_status"
        case lastAppliedPolicyRevision = "last_applied_policy_revision"
        case lastApplyResult = "last_apply_result"
        case errorCode = "error_code"
        case apnsToken = "apns_token"
        case policySyncSucceeded = "policy_sync_succeeded"
    }
}

enum NativeEnforcementStatus: String, Encodable, Sendable {
    case active, stale, error, unavailable, unknown
}

enum NativeApplyResult: String, Encodable, Sendable {
    case applied, noChange = "no_change", failed, unavailable, unknown
}

struct NativePolicyAck: Encodable, Sendable {
    let revision: Int
}

struct NativeAPIEnvelope<Value: Decodable>: Decodable {
    let data: Value
}

extension JSONDecoder {
    static func nativeAPI() -> JSONDecoder {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { decoder in
            let value = try decoder.singleValueContainer().decode(String.self)
            let fractional = ISO8601DateFormatter()
            fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
            if let date = fractional.date(from: value) { return date }
            let standard = ISO8601DateFormatter()
            standard.formatOptions = [.withInternetDateTime]
            if let date = standard.date(from: value) { return date }
            throw DecodingError.dataCorruptedError(in: try decoder.singleValueContainer(), debugDescription: "Invalid RFC3339 date")
        }
        return decoder
    }
}
