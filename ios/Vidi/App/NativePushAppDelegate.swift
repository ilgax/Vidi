import Foundation
import UIKit

extension Notification.Name {
    static let nativePushTokenDidChange = Notification.Name("dev.ilgax.vidi.native-push-token-did-change")
}

enum NativePushTokenStore {
    private static let key = "vidi.native-apns-token"

    static var current: String? {
        let value = UserDefaults.standard.string(forKey: key)?.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let value, !value.isEmpty else { return nil }
        return value
    }

    static func store(deviceToken: Data) {
        let token = deviceToken.map { String(format: "%02x", $0) }.joined()
        guard token != current else { return }
        UserDefaults.standard.set(token, forKey: key)
        NotificationCenter.default.post(name: .nativePushTokenDidChange, object: nil)
    }
}

@MainActor
final class NativePushAppDelegate: NSObject, UIApplicationDelegate {
    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
    ) -> Bool {
        application.registerForRemoteNotifications()
        return true
    }

    func application(
        _ application: UIApplication,
        didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data
    ) {
        NativePushTokenStore.store(deviceToken: deviceToken)
    }

    func application(
        _ application: UIApplication,
        didFailToRegisterForRemoteNotificationsWithError error: Error
    ) {
        // Foreground reconciliation remains authoritative even if APNs
        // registration is temporarily unavailable. A later app launch retries.
    }

    func application(
        _ application: UIApplication,
        didReceiveRemoteNotification userInfo: [AnyHashable: Any],
        fetchCompletionHandler completionHandler: @escaping (UIBackgroundFetchResult) -> Void
    ) {
        guard userInfo["vidi_action"] as? String == "policy_sync" else {
            completionHandler(.noData)
            return
        }

        Task { @MainActor in
            let coordinator = PolicyReconciliationCoordinator()
            let synchronized = await coordinator.reconcile()
            completionHandler(synchronized ? .newData : .failed)
        }
    }
}
