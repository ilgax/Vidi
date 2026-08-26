import SwiftUI

@main
@MainActor
struct VidiApp: App {
    @UIApplicationDelegateAdaptor(NativePushAppDelegate.self) private var appDelegate
    @StateObject private var coordinator = PolicyReconciliationCoordinator()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        WindowGroup {
            NativePolicyStatusView(coordinator: coordinator)
                .task {
                    await coordinator.reconcile()
                }
                .onReceive(NotificationCenter.default.publisher(for: .nativePushTokenDidChange)) { _ in
                    Task { await coordinator.reconcile() }
                }
        }
        .onChange(of: scenePhase) { phase in
            guard phase == .active else { return }
            Task { await coordinator.reconcile() }
        }
    }
}

private struct NativePolicyStatusView: View {
    @ObservedObject var coordinator: PolicyReconciliationCoordinator

    var body: some View {
        VStack(spacing: 16) {
            Text("Vidi")
                .font(.title.bold())

            Text(coordinator.lastMessage)
                .multilineTextAlignment(.center)
                .foregroundStyle(.secondary)

            Button("Authorize Family Controls") {
                Task {
                    await coordinator.requestAuthorizationAndReconcile()
                }
            }

            Button("Refresh policy") {
                Task {
                    await coordinator.reconcile()
                }
            }
        }
        .padding()
    }
}
