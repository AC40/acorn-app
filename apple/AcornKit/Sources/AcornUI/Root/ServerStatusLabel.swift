import SwiftUI

/// Server name with live connection status (sidebar footer, settings).
struct ServerStatusLabel: View {
    @Environment(AcornStore.self) private var store
    var body: some View {
        HStack(spacing: 7) {
            Circle().fill(color).frame(width: 7, height: 7)
            Text(store.serverInfo?.name ?? store.account.serverName).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
            Spacer(minLength: 0)
            Text(stateText).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
        }
        .accessibilityElement(children: .combine)
    }

    private var color: Color {
        switch store.streamState {
        case .connected: return AcornColor.moss
        case .connecting, .idle: return AcornColor.amber
        case .waiting, .unauthorized: return AcornColor.rust
        }
    }

    private var stateText: String {
        switch store.streamState {
        case .connected: return String(localized: "Live")
        case .connecting, .idle: return String(localized: "Connecting")
        case .waiting: return String(localized: "Offline")
        case .unauthorized: return String(localized: "Signed out")
        }
    }
}
