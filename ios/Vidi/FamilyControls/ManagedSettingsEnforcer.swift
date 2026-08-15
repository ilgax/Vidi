import Foundation

#if canImport(FamilyControls) && canImport(ManagedSettings)
import FamilyControls
import ManagedSettings
#endif

enum ManagedSettingsEnforcementError: LocalizedError {
    case frameworkUnavailable
    case bundleIdentifierResolutionUnavailable

    var errorDescription: String? {
        switch self {
        case .frameworkUnavailable: return "ManagedSettings is unavailable in this build."
        case .bundleIdentifierResolutionUnavailable:
            return "No verified public mapping from MDM bundle IDs to Family Controls application tokens is configured."
        }
    }
}

@MainActor
protocol ManagedSettingsEnforcing: AnyObject {
    func apply(_ policy: NativePolicy) async throws
    func clear() throws
}

#if canImport(FamilyControls) && canImport(ManagedSettings)
@available(iOS 16.0, *)
protocol ApplicationTokenResolving {
    func tokens(forBundleIdentifiers identifiers: Set<String>) async throws -> Set<ApplicationToken>
}

@available(iOS 16.0, *)
struct UnavailableApplicationTokenResolver: ApplicationTokenResolving {
    func tokens(forBundleIdentifiers identifiers: Set<String>) async throws -> Set<ApplicationToken> {
        throw ManagedSettingsEnforcementError.bundleIdentifierResolutionUnavailable
    }
}
#endif

// ApplicationTokenResolving is a TEMPORARY feasibility boundary, not a
// permanent part of the enforcement design. It exists only because the
// Windows phase cannot verify Apple's SDK. The macOS/Xcode phase will
// investigate using Apple's public APIs resembling
// `Application(bundleIdentifier:)` with
// `ManagedSettingsStore.application.blockedApplications`, which would remove
// the need for token-based `ManagedSettingsStore.shield.applications`. If that
// direct bundle-ID path is confirmed against the actual Xcode SDK, this
// protocol can be removed entirely. It is retained here only because removing
// it now would invent an unverified replacement; do not treat token resolution
// as a production-enforcement mechanism.

// This service intentionally has no string-to-ApplicationToken conversion. A
// future resolver must be validated against the deployed Family Controls
// entitlement model on macOS/Xcode and real devices before it is injected.
@MainActor
final class ManagedSettingsEnforcer: ManagedSettingsEnforcing {
    #if canImport(FamilyControls) && canImport(ManagedSettings)
    private let store: ManagedSettingsStore
    private let tokenResolver: any ApplicationTokenResolving

    @available(iOS 16.0, *)
    init(tokenResolver: any ApplicationTokenResolving) {
        self.store = ManagedSettingsStore()
        self.tokenResolver = tokenResolver
    }

    convenience init() {
        if #available(iOS 16.0, *) {
            self.init(tokenResolver: UnavailableApplicationTokenResolver())
        } else {
            fatalError("Vidi native enforcement requires iOS 16 or later")
        }
    }
    #else
    init() {}
    #endif

    func apply(_ policy: NativePolicy) async throws {
        #if canImport(FamilyControls) && canImport(ManagedSettings)
        guard #available(iOS 16.0, *) else { throw ManagedSettingsEnforcementError.frameworkUnavailable }
        let identifiers = policy.blockedBundleIdentifiers()
        if identifiers.isEmpty {
            store.shield.applications = nil
            return
        }
        let tokens = try await tokenResolver.tokens(forBundleIdentifiers: identifiers)
        store.shield.applications = tokens.isEmpty ? nil : tokens
        #else
        throw ManagedSettingsEnforcementError.frameworkUnavailable
        #endif
    }

    func clear() throws {
        #if canImport(FamilyControls) && canImport(ManagedSettings)
        guard #available(iOS 16.0, *) else { throw ManagedSettingsEnforcementError.frameworkUnavailable }
        store.shield.applications = nil
        #else
        throw ManagedSettingsEnforcementError.frameworkUnavailable
        #endif
    }
}
