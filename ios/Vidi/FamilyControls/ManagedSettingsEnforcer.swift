import Foundation

#if canImport(ManagedSettings)
import ManagedSettings
#endif

enum ManagedSettingsEnforcementError: LocalizedError {
    case frameworkUnavailable

    var errorDescription: String? {
        switch self {
        case .frameworkUnavailable:
            return "ManagedSettings is unavailable in this build."
        }
    }
}

@MainActor
protocol ManagedSettingsEnforcing: AnyObject {
    func apply(_ policy: NativePolicy) async throws
    func clearTemporaryBlocks() throws
    func clear() throws
}

@MainActor
final class ManagedSettingsEnforcer: ManagedSettingsEnforcing {
    private let persistedAlwaysBlockKey = "vidi.always-blocked-bundle-identifiers"
    private var alwaysBlockedIdentifiers: Set<String>
    private var expirationTask: Task<Void, Never>?

    #if canImport(ManagedSettings)
    private let store: ManagedSettingsStore

    @available(iOS 16.0, *)
    init() {
        self.store = ManagedSettingsStore()
        self.alwaysBlockedIdentifiers = Set(UserDefaults.standard.stringArray(forKey: persistedAlwaysBlockKey) ?? [])
        self.store.application.blockedApplications = self.alwaysBlockedApplications()
    }
    #else
    init() {
        self.alwaysBlockedIdentifiers = Set(UserDefaults.standard.stringArray(forKey: persistedAlwaysBlockKey) ?? [])
    }
    #endif

    func apply(_ policy: NativePolicy) async throws {
        #if canImport(ManagedSettings)
        guard #available(iOS 16.0, *) else {
            throw ManagedSettingsEnforcementError.frameworkUnavailable
        }

        expirationTask?.cancel()
        let clock = TrustedPolicyClock(serverTime: policy.serverTime)
        alwaysBlockedIdentifiers = Set(
            policy.apps
                .filter { $0.alwaysBlock }
                .map(\.identifier)
                .filter { !$0.caseInsensitiveCompare(NativePolicy.nativeBundleIdentifier).isOrderedSame }
        )
        UserDefaults.standard.set(Array(alwaysBlockedIdentifiers), forKey: persistedAlwaysBlockKey)
        apply(policy, clock: clock)
        scheduleExpiration(for: policy, clock: clock)
        #else
        throw ManagedSettingsEnforcementError.frameworkUnavailable
        #endif
    }

    func clearTemporaryBlocks() throws {
        #if canImport(ManagedSettings)
        guard #available(iOS 16.0, *) else {
            throw ManagedSettingsEnforcementError.frameworkUnavailable
        }
        expirationTask?.cancel()
        store.application.blockedApplications = alwaysBlockedApplications()
        #else
        throw ManagedSettingsEnforcementError.frameworkUnavailable
        #endif
    }

    func clear() throws {
        #if canImport(ManagedSettings)
        guard #available(iOS 16.0, *) else {
            throw ManagedSettingsEnforcementError.frameworkUnavailable
        }

        expirationTask?.cancel()
        expirationTask = nil
        alwaysBlockedIdentifiers = []
        UserDefaults.standard.removeObject(forKey: persistedAlwaysBlockKey)
        store.application.blockedApplications = nil
        #else
        throw ManagedSettingsEnforcementError.frameworkUnavailable
        #endif
    }

    #if canImport(ManagedSettings)
    @available(iOS 16.0, *)
    private func alwaysBlockedApplications() -> Set<Application>? {
        let applications = Set(
            alwaysBlockedIdentifiers
                .filter { !$0.caseInsensitiveCompare(NativePolicy.nativeBundleIdentifier).isOrderedSame }
                .map { Application(bundleIdentifier: $0) }
        )
        return applications.isEmpty ? nil : applications
    }

    @available(iOS 16.0, *)
    private func apply(_ policy: NativePolicy, clock: TrustedPolicyClock) {
        let applications = Set(
            policy.blockedBundleIdentifiers(using: clock).map {
                Application(bundleIdentifier: $0)
            }
        )
        store.application.blockedApplications = applications.isEmpty ? nil : applications
    }

    @available(iOS 16.0, *)
    private func scheduleExpiration(for policy: NativePolicy, clock: TrustedPolicyClock) {
        guard let expiration = policy.apps.compactMap(\.temporaryBlockUntil).filter({ $0 > clock.now() }).min() else {
            return
        }
        let delay = max(0, expiration.timeIntervalSince(clock.now()))
        expirationTask = Task { [weak self] in
            do {
                try await Task.sleep(nanoseconds: UInt64(delay * 1_000_000_000))
            } catch {
                return
            }
            guard !Task.isCancelled else { return }
            self?.apply(policy, clock: clock)
            self?.scheduleExpiration(for: policy, clock: clock)
        }
    }
    #endif
}
