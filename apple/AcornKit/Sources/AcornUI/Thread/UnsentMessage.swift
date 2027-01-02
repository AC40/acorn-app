import SwiftUI

extension Item {
    var unsentId: String? { isLocal ? clientId : nil }

    var localSend: LocalSend? {
        guard unsentId != nil, case .userMessage(let d) = payload else { return nil }
        return d.local
    }

    var isHeldBack: Bool { localSend?.stage == .waiting || localSend?.stage == .uploading }
}

struct UnsentFooter: View {
    var item: Item
    var send: LocalSend

    var body: some View {
        switch send.stage {
        case .uploading:
            Text("Uploading files…")
        case .sending:
            Text("Sending…")
        case .waiting where send.unconfirmed == true:
            Label("Not confirmed yet", systemImage: "clock")
                .help("The connection broke before the server answered. Acorn asks it again by itself, and the message never arrives twice.")
        case .waiting:
            Label("Waiting for connection", systemImage: "clock")
                .help("It goes out by itself as soon as the server can be reached. Right-click to change or delete it.")
        case .failed:
            VStack(alignment: .trailing, spacing: 6) {
                Label(send.unconfirmed == true ? "Not confirmed, check the chat first" : "Not sent", systemImage: "exclamationmark.circle.fill")
                    .font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.rust)
                let why = [send.message, send.hint].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " ")
                if !why.isEmpty {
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

struct UnsentActions: View {
    var item: Item
    /// Red in the menu. As a button in the row it has no destructive role:
    /// macOS then drops the click while the window is not the active one.
    var inMenu = true
    @Environment(AcornStore.self) private var store
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?

    var body: some View { SteadyItems { items } }

    @ViewBuilder private var items: some View {
        if let id = item.unsentId, let send = item.localSend, send.stage != .sending {
            if send.stage == .failed {
                Button("Resend", systemImage: "arrow.clockwise") { store.outbox.resend(id) }
                    .accessibilityIdentifier("unsent.resend")
            }
            if let focus, send.stage == .failed || send.unconfirmed != true {
                Button("Edit", systemImage: "pencil") { focus.draft.editUnsent = id }
                    .accessibilityIdentifier("unsent.edit")
            }
            Button("Delete", systemImage: "trash", role: inMenu ? .destructive : nil) {
                withAnimation(Motion.standard) { store.outbox.delete(id) }
            }
            .accessibilityIdentifier("unsent.delete")
        }
    }
}
