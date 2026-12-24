import SwiftUI

extension Item {
    /// The outbox id of a message this device has not handed over yet.
    var unsentId: String? { id.hasPrefix("local-") ? clientId : nil }

    /// How far it has come.
    var localSend: LocalSend? {
        guard unsentId != nil, case .userMessage(let d) = payload else { return nil }
        return d.local
    }
}

/// Under a message that is not sent: where it is, and what the user can do.
struct UnsentFooter: View {
    var item: Item
    var send: LocalSend

    var body: some View {
        switch send.stage {
        case .uploading:
            Text("Uploading files…")
        case .sending:
            Text("Sending…")
        case .waiting:
            Label("Waiting for connection", systemImage: "clock")
                .help("It goes out by itself as soon as the server can be reached. Right-click to change or delete it.")
        case .failed:
            VStack(alignment: .trailing, spacing: 6) {
                Label("Not sent", systemImage: "exclamationmark.circle.fill")
                    .font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.rust)
                if let why = [send.message, send.hint].compactMap({ $0 }).filter({ !$0.isEmpty }).nilIfEmpty?.joined(separator: " ") {
                    Text(why).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        .multilineTextAlignment(.trailing).fixedSize(horizontal: false, vertical: true)
                }
                HStack(spacing: 6) { UnsentActions(item: item, inMenu: false) }
                    .labelStyle(.titleOnly)
                    .buttonStyle(.acornSecondary(small: true))
            }
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("unsent.failed")
        }
    }
}

/// Resend, Edit and Delete: under a message that was refused, in the menu of
/// one that waits.
struct UnsentActions: View {
    var item: Item
    /// Red in the menu. As a button in the row it has no destructive role:
    /// macOS then drops the click while the window is not the active one.
    var inMenu = true
    @Environment(AcornStore.self) private var store
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?

    var body: some View {
        if let id = item.unsentId, let send = item.localSend, send.stage != .sending {
            if send.stage == .failed {
                Button("Resend", systemImage: "arrow.clockwise") { store.outbox.resend(id) }
                    .accessibilityIdentifier("unsent.resend")
            }
            if let focus {
                Button("Edit", systemImage: "pencil") { focus.editUnsent = id }
                    .accessibilityIdentifier("unsent.edit")
            }
            Button("Delete", systemImage: "trash", role: inMenu ? .destructive : nil) {
                withAnimation(Motion.gentle(Motion.standard)) { store.outbox.delete(id) }
            }
            .accessibilityIdentifier("unsent.delete")
        }
    }
}

extension Array {
    var nilIfEmpty: Self? { isEmpty ? nil : self }
}
