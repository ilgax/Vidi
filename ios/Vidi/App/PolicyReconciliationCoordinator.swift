import Combine
import Foundation

@MainActor
final class PolicyReconciliationCoordinator: ObservableObject {
    @Published private(set) var lastMessage = "Not synchronized"

    private let credentialStore: any NativeCredentialStoring
    private let authorization: any FamilyControlsAuthorizing
    private let enforcer: any ManagedSettingsEnforcing
    private var isReconciling = false

    init(
        credentialStore: (any NativeCredentialStoring)? = nil,
        authorization: (any FamilyControlsAuthorizing)? = nil,
        enforcer: (any ManagedSettingsEnforcing)? = nil
    ) {
        self.credentialStore = credentialStore ?? KeychainNativeCredentialStore()
        self.authorization = authorization ?? FamilyControlsAuthorizationService()
        self.enforcer = enforcer ?? ManagedSettingsEnforcer()
    }

    func requestAuthorizationAndReconcile() async {
        do {
            try await authorization.requestAuthorization()
            await reconcile()
        } catch {
            lastMessage = error.localizedDescription
        }
    }

    // reconcile is safe to call from launch, foreground, manual refresh, and a
    // future APNs nudge. A single-flight guard prevents duplicate concurrent
    // reconciliations, and it never prompts for Family Controls authorization:
    // authorization remains an explicit user action (requestAuthorizationAndReconcile).
    func reconcile() async {
        guard !isReconciling else { return }
        isReconciling = true
        defer { isReconciling = false }

        do {
            let configuration = try ManagedConfigurationReader.load()
            let client = try NativeAPIClient(configuration: configuration, credentialStore: credentialStore)
            let familyControlsStatus = authorization.currentStatus()
            guard familyControlsStatus == .authorized else {
                try? enforcer.clearTemporaryBlocks()
                try await client.reportStatus(NativeClientStatusReport(
                    clientVersion: clientVersion,
                    familyControlsStatus: familyControlsStatus,
                    enforcementStatus: .unavailable,
                    lastAppliedPolicyRevision: nil,
                    lastApplyResult: .unavailable,
                    errorCode: "family_controls_not_authorized",
                    apnsToken: nil,
                    policySyncSucceeded: false
                ))
                lastMessage = "Family Controls authorization is required."
                return
            }

            let policy = try await client.fetchPolicy()
            do {
                try await enforcer.apply(policy)
                try await client.acknowledge(policyRevision: policy.revision)
                try await client.reportStatus(NativeClientStatusReport(
                    clientVersion: clientVersion,
                    familyControlsStatus: familyControlsStatus,
                    enforcementStatus: .active,
                    lastAppliedPolicyRevision: policy.revision,
                    lastApplyResult: .applied,
                    errorCode: nil,
                    apnsToken: nil,
                    policySyncSucceeded: true
                ))
                lastMessage = "Policy revision \(policy.revision) synchronized."
            } catch {
                try await client.reportStatus(NativeClientStatusReport(
                    clientVersion: clientVersion,
                    familyControlsStatus: familyControlsStatus,
                    enforcementStatus: .unavailable,
                    lastAppliedPolicyRevision: nil,
                    lastApplyResult: .unavailable,
                    errorCode: "managed_settings_unavailable",
                    apnsToken: nil,
                    policySyncSucceeded: false
                ))
                lastMessage = error.localizedDescription
            }
        } catch {
            // Managed configuration may legitimately be missing before the
            // first MDM ApplicationConfiguration delivery; keep the failure
            // visible as state rather than crashing. Leave an already-applied
            // policy alone while a transient fetch fails: its monotonic
            // expiration task remains responsible for temporary blocks, and
            // ManagedSettingsEnforcer clears temporary state on relaunch.
            lastMessage = error.localizedDescription
        }
    }

    private var clientVersion: String {
        Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "unknown"
    }
}
