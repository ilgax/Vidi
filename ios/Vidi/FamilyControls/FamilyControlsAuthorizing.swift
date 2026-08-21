import Foundation

#if canImport(FamilyControls)
import FamilyControls
#endif

enum FamilyControlsStatus: String, Encodable, Sendable {
    case authorized
    case denied
    case notDetermined = "not_determined"
    case unknown
}

enum FamilyControlsAuthorizationError: LocalizedError {
    case frameworkUnavailable

    var errorDescription: String? { "Family Controls is unavailable in this build." }
}

@MainActor
protocol FamilyControlsAuthorizing: AnyObject {
    func currentStatus() -> FamilyControlsStatus
    func requestAuthorization() async throws
}

@MainActor
final class FamilyControlsAuthorizationService: FamilyControlsAuthorizing {
    func currentStatus() -> FamilyControlsStatus {
        #if canImport(FamilyControls)
        if #available(iOS 16.0, *) {
            if #available(iOS 26.4, *) {
                switch AuthorizationCenter.shared.authorizationStatus {
                case .approved, .approvedWithDataAccess:
                    return .authorized
                case .denied:
                    return .denied
                case .notDetermined:
                    return .notDetermined
                @unknown default:
                    return .unknown
                }
            } else {
                switch AuthorizationCenter.shared.authorizationStatus {
                case .approved:
                    return .authorized
                case .denied:
                    return .denied
                case .notDetermined:
                    return .notDetermined
                @unknown default:
                    return .unknown
                }
            }
        }
        #endif
        return .unknown
    }

    func requestAuthorization() async throws {
        #if canImport(FamilyControls)
        guard #available(iOS 16.0, *) else { throw FamilyControlsAuthorizationError.frameworkUnavailable }
        try await AuthorizationCenter.shared.requestAuthorization(for: .individual)
        #else
        throw FamilyControlsAuthorizationError.frameworkUnavailable
        #endif
    }
}
