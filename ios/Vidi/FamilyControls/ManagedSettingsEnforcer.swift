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
    func clear() throws
}

@MainActor
final class ManagedSettingsEnforcer: ManagedSettingsEnforcing {
    #if canImport(ManagedSettings)
    private let store: ManagedSettingsStore

    @available(iOS 16.0, *)
    init() {
        self.store = ManagedSettingsStore()
    }
    #else
    init() {}
    #endif

    func apply(_ policy: NativePolicy) async throws {
        #if canImport(ManagedSettings)
        guard #available(iOS 16.0, *) else {
            throw ManagedSettingsEnforcementError.frameworkUnavailable
        }

        let applications = Set(
            policy.blockedBundleIdentifiers().map {
                Application(bundleIdentifier: $0)
            }
        )

        store.application.blockedApplications =
            applications.isEmpty ? nil : applications
        #else
        throw ManagedSettingsEnforcementError.frameworkUnavailable
        #endif
    }

    func clear() throws {
        #if canImport(ManagedSettings)
        guard #available(iOS 16.0, *) else {
            throw ManagedSettingsEnforcementError.frameworkUnavailable
        }

        store.application.blockedApplications = nil
        #else
        throw ManagedSettingsEnforcementError.frameworkUnavailable
        #endif
    }
}
