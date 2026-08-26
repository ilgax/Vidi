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
            _ = await reconcile()
        } catch {
            lastMessage = error.localizedDescription
        }
    }

    @discardableResult
    func reconcile() async -> Bool {
        guard !isReconciling else { return true }
        isReconciling = true
        defer { isReconciling = false }

        do {
            let configuration = try ManagedConfigurationReader.load()
            let client = try NativeAPIClient(configuration: configuration, credentialStore: credentialStore)
            let familyControlsStatus = authorization.currentStatus()
            let apnsToken = NativePushTokenStore.current
            guard familyControlsStatus == .authorized else {
                try? enforcer.clearTemporaryBlocks()
                try await client.reportStatus(NativeClientStatusReport(
                    clientVersion: clientVersion,
                    familyControlsStatus: familyControlsStatus,
                    enforcementStatus: .unavailable,
                    lastAppliedPolicyRevision: nil,
                    lastApplyResult: .unavailable,
                    errorCode: "family_controls_not_authorized",
                    apnsToken: apnsToken,
                    policySyncSucceeded: false
                ))
                lastMessage = "Family Controls authorization is required."
                return true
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
                    apnsToken: apnsToken,
                    policySyncSucceeded: true
                ))
                lastMessage = "Policy revision \(policy.revision) synchronized."
                return true
            } catch {
                try await client.reportStatus(NativeClientStatusReport(
                    clientVersion: clientVersion,
                    familyControlsStatus: familyControlsStatus,
                    enforcementStatus: .unavailable,
                    lastAppliedPolicyRevision: nil,
                    lastApplyResult: .unavailable,
                    errorCode: "managed_settings_unavailable",
                    apnsToken: apnsToken,
                    policySyncSucceeded: false
                ))
                lastMessage = error.localizedDescription
                return false
            }
        } catch {
            lastMessage = error.localizedDescription
            return false
        }
    }

    private var clientVersion: String {
        Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "unknown"
    }
}
