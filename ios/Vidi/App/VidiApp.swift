import SwiftUI

@main
struct VidiApp: App {
    var body: some Scene {
        WindowGroup {
            NativePolicyStatusView()
        }
    }
}

private struct NativePolicyStatusView: View {
    @StateObject private var coordinator = PolicyReconciliationCoordinator()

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
