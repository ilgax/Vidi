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

private struct PersistedManagedSettingsState: Codable {
    let policy: NativePolicy
    let serverReference: Date
    let uptimeReference: TimeInterval
}

@MainActor
final class ManagedSettingsEnforcer: ManagedSettingsEnforcing {
    private let persistedAlwaysBlockKey = "vidi.always-blocked-bundle-identifiers"
    private let persistedEnforcementStateKey = "vidi.managed-settings-enforcement-state"
    private var alwaysBlockedIdentifiers: Set<String>
    private var expirationTask: Task<Void, Never>?

    #if canImport(ManagedSettings)
    private let store: ManagedSettingsStore

    @available(iOS 16.0, *)
    init() {
        self.store = ManagedSettingsStore()
        self.alwaysBlockedIdentifiers = Set(
            UserDefaults.standard.stringArray(forKey: persistedAlwaysBlockKey) ?? []
        )
        restorePersistedTemporaryPolicy()
    }
    #else
    init() {
        self.alwaysBlockedIdentifiers = Set(
            UserDefaults.standard.stringArray(forKey: persistedAlwaysBlockKey) ?? []
        )
    }
    #endif

    func apply(_ policy: NativePolicy) async throws {
        #if canImport(ManagedSettings)
        guard #available(iOS 16.0, *) else {
            throw ManagedSettingsEnforcementError.frameworkUnavailable
        }

        expirationTask?.cancel()
        expirationTask = nil
        let clock = TrustedPolicyClock(serverTime: policy.serverTime)
        alwaysBlockedIdentifiers = Set(
            policy.apps
                .filter { $0.alwaysBlock }
                .map(\.identifier)
                .filter {
                    $0.caseInsensitiveCompare(NativePolicy.nativeBundleIdentifier) != .orderedSame
                }
        )
        UserDefaults.standard.set(
            Array(alwaysBlockedIdentifiers),
            forKey: persistedAlwaysBlockKey
        )
        apply(policy, clock: clock)
        persistTemporaryState(policy, clock: clock)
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
        expirationTask = nil
        UserDefaults.standard.removeObject(forKey: persistedEnforcementStateKey)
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
        UserDefaults.standard.removeObject(forKey: persistedEnforcementStateKey)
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
                .filter {
                    $0.caseInsensitiveCompare(NativePolicy.nativeBundleIdentifier) != .orderedSame
                }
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
    private func restorePersistedTemporaryPolicy() {
        guard
            let data = UserDefaults.standard.data(forKey: persistedEnforcementStateKey),
            let state = try? JSONDecoder().decode(PersistedManagedSettingsState.self, from: data)
        else {
            return
        }

        let persistedClock = TrustedPolicyClock(
            serverTime: state.serverReference,
            localReference: Date(),
            uptimeReference: state.uptimeReference
        )
        let clock = persistedClock.restored()

        alwaysBlockedIdentifiers = Set(
            state.policy.apps
                .filter { $0.alwaysBlock }
                .map(\.identifier)
                .filter {
                    $0.caseInsensitiveCompare(NativePolicy.nativeBundleIdentifier) != .orderedSame
                }
        )
        UserDefaults.standard.set(
            Array(alwaysBlockedIdentifiers),
            forKey: persistedAlwaysBlockKey
        )

        // Re-apply the still-active policy using only trusted monotonic time.
        // If the process merely relaunched, the original uptime anchor remains
        // exact. If the device rebooted, TrustedPolicyClock conservatively
        // re-anchors the finite countdown to the new boot rather than trusting
        // a user-controlled wall clock and expiring the block early.
        apply(state.policy, clock: clock)
        persistTemporaryState(state.policy, clock: clock)
        scheduleExpiration(for: state.policy, clock: clock)
    }

    @available(iOS 16.0, *)
    private func persistTemporaryState(_ policy: NativePolicy, clock: TrustedPolicyClock) {
        let now = clock.now()
        let activeApps = policy.apps.filter { app in
            app.alwaysBlock || (app.temporaryBlockUntil ?? .distantPast) > now
        }
        let hasActiveTemporaryBlock = activeApps.contains { app in
            !app.alwaysBlock && (app.temporaryBlockUntil ?? .distantPast) > now
        }

        guard hasActiveTemporaryBlock else {
            UserDefaults.standard.removeObject(forKey: persistedEnforcementStateKey)
            return
        }

        let persistedPolicy = NativePolicy(
            revision: policy.revision,
            platform: policy.platform,
            serverTime: policy.serverTime,
            apps: activeApps
        )
        let state = PersistedManagedSettingsState(
            policy: persistedPolicy,
            serverReference: clock.serverReference,
            uptimeReference: clock.uptimeReference
        )
        if let data = try? JSONEncoder().encode(state) {
            UserDefaults.standard.set(data, forKey: persistedEnforcementStateKey)
        }
    }

    @available(iOS 16.0, *)
    private func scheduleExpiration(for policy: NativePolicy, clock: TrustedPolicyClock) {
        let now = clock.now()
        let expiration = policy.apps
            .filter { !$0.alwaysBlock }
            .compactMap(\.temporaryBlockUntil)
            .filter { $0 > now }
            .min()

        guard let expiration else {
            expirationTask = nil
            return
        }

        let delay = max(0, expiration.timeIntervalSince(now))
        expirationTask = Task { [weak self] in
            do {
                try await Task.sleep(nanoseconds: UInt64(delay * 1_000_000_000))
            } catch {
                return
            }
            guard !Task.isCancelled, let self else { return }
            self.apply(policy, clock: clock)
            self.persistTemporaryState(policy, clock: clock)
            self.scheduleExpiration(for: policy, clock: clock)
        }
    }
    #endif
}
