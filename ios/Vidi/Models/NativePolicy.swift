import Foundation

struct NativePolicy: Codable, Sendable, Equatable {
    let revision: Int
    let platform: String
    let serverTime: Date
    let apps: [NativePolicyApp]

    enum CodingKeys: String, CodingKey {
        case revision, platform, apps
        case serverTime = "server_time"
    }

    static var nativeBundleIdentifier: String {
        Bundle.main.bundleIdentifier ?? "dev.ilgax.vidi"
    }

    func blockedBundleIdentifiers(
        at date: Date = .now,
        protectedBundleIdentifier: String = NativePolicy.nativeBundleIdentifier
    ) -> Set<String> {
        Set(apps.compactMap { app -> String? in
            guard app.alwaysBlock || (app.temporaryBlockUntil ?? .distantPast) > date else {
                return nil
            }
            guard app.identifier.caseInsensitiveCompare(protectedBundleIdentifier) != .orderedSame else {
                return nil
            }
            return app.identifier
        })
    }

    func blockedBundleIdentifiers(
        using clock: TrustedPolicyClock,
        protectedBundleIdentifier: String = NativePolicy.nativeBundleIdentifier
    ) -> Set<String> {
        blockedBundleIdentifiers(
            at: clock.now(),
            protectedBundleIdentifier: protectedBundleIdentifier
        )
    }

    func blockedBundleIdentifiers(
        using clock: TrustedPolicyClock,
        localDate: Date,
        uptime: TimeInterval,
        protectedBundleIdentifier: String = NativePolicy.nativeBundleIdentifier
    ) -> Set<String> {
        blockedBundleIdentifiers(
            at: clock.date(localDate: localDate, uptime: uptime),
            protectedBundleIdentifier: protectedBundleIdentifier
        )
    }
}

/// A policy clock anchored to the server timestamp and the device's monotonic
/// uptime. Wall-clock changes after receipt therefore cannot extend or shorten
/// a temporary block while the current boot remains active.
struct TrustedPolicyClock: Sendable, Equatable {
    let serverReference: Date
    let localReference: Date
    let uptimeReference: TimeInterval

    init(
        serverTime: Date,
        localReference: Date,
        uptimeReference: TimeInterval
    ) {
        self.serverReference = serverTime
        self.localReference = localReference
        self.uptimeReference = uptimeReference
    }

    init(serverTime: Date) {
        self.init(
            serverTime: serverTime,
            localReference: Date(),
            uptimeReference: ProcessInfo.processInfo.systemUptime
        )
    }

    /// Restore a persisted trusted clock without trusting the current wall
    /// clock. If uptime moved backwards, the device rebooted; conservatively
    /// restart the remaining monotonic countdown from this boot rather than
    /// allowing a user-controlled wall clock to expire a restriction early.
    func restored(currentUptime: TimeInterval = ProcessInfo.processInfo.systemUptime) -> TrustedPolicyClock {
        guard currentUptime < uptimeReference else { return self }
        return TrustedPolicyClock(
            serverTime: serverReference,
            localReference: Date(),
            uptimeReference: currentUptime
        )
    }

    func date(localDate: Date, uptime: TimeInterval) -> Date {
        let monotonicElapsed = uptime - uptimeReference
        if monotonicElapsed >= 0 {
            return serverReference.addingTimeInterval(monotonicElapsed)
        }
        // A negative uptime delta can only occur before a persisted clock is
        // explicitly restored after reboot. Never let that path advance the
        // trusted clock from a user-controlled wall-clock jump.
        return serverReference
    }

    func now() -> Date {
        date(
            localDate: Date(),
            uptime: ProcessInfo.processInfo.systemUptime
        )
    }
}

struct NativePolicyApp: Codable, Sendable, Equatable {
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
