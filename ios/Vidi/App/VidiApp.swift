import SwiftUI

@main
struct VidiApp: App {
    @StateObject private var coordinator = PolicyReconciliationCoordinator()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        WindowGroup {
            NativePolicyStatusView(coordinator: coordinator)
        }
        .onChange(of: scenePhase) { _, phase in
            // Reconcile on initial launch and whenever the app returns to the
            // foreground, so policy correctness does not depend on APNs. A
            // future APNs nudge will call coordinator.reconcile() directly.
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
                Task { await coordinator.requestAuthorizationAndReconcile() }
            }
            Button("Refresh policy") {
                Task { await coordinator.reconcile() }
            }
        }
        .padding()
    }
}
