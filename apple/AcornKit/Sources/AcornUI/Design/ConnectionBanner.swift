import AcornKit
import SwiftUI

/// Shows when the live connection is down, with a reconnect button. It stays
/// while the app tries again: the page under it must not jump at each try.
struct ConnectionBanner: View {
    var state: StreamState
    var reconnect: () -> Void

    struct Message: Equatable {
        var icon: String
        var title: String
        var detail: Detail
        enum Detail: Equatable { case trying, next(Date), text(String) }
    }

    static func message(_ state: StreamState) -> Message? {
        switch state {
        case .waiting(let retryAt, _, let error) where state.isOffline: Message(icon: "wifi.slash", title: error?.message ?? String(localized: "Offline"), detail: .next(retryAt))
        case .connecting(_, let error) where state.isOffline: Message(icon: "wifi.slash", title: error?.message ?? String(localized: "Offline"), detail: .trying)
        case .unauthorized: Message(icon: "key.slash", title: String(localized: "This device was signed out."), detail: .text(String(localized: "Pair it again from Settings › Server & Devices.")))
        default: nil
        }
    }

    /// What VoiceOver says when the connection changes: once that it is gone, once that it is back.
    /// The app's root says it: an iPhone has a banner on each page of a stack.
    static func announcement(from old: StreamState, to new: StreamState) -> Announcement? {
        if message(old) != nil, new == .connected { return Announcement(String(localized: "Connected again")) }
        guard message(old) == nil || new == .unauthorized, let now = message(new) else { return nil }
        return Announcement(now.title, isUrgent: true)
    }

    var body: some View {
        // Opens in place: a fade alone drew the banner over the content
        // while the content was still moving down.
        if let message = Self.message(state) { banner(message).transition(.reveal) }
    }

    private func words(_ detail: Message.Detail) -> String {
        switch detail {
        case .trying: String(localized: "Reconnecting now")
        case .next(let date): String(localized: "Reconnecting \(date.formatted(.relative(presentation: .named)))")
        case .text(let text): text
        }
    }

    @ViewBuilder private func words(_ message: Message) -> some View {
        Text(message.title).font(.acornCallout.weight(.semibold))
        TimelineView(.periodic(from: .now, by: 1)) { _ in
            Text(words(message.detail)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
        }
    }

    private func banner(_ message: Message) -> some View {
        HStack(spacing: Space.s) {
            Image(systemName: message.icon).foregroundStyle(AcornColor.amber)
            // One line where it fits, else two: a phone broke the words apart.
            ViewThatFits(in: .horizontal) {
                HStack(spacing: Space.s) { words(message) }.lineLimit(1)
                VStack(alignment: .leading, spacing: 1) { words(message) }
            }
            Spacer(minLength: 0)
            if state != .unauthorized {
                Button("Reconnect", action: reconnect).buttonStyle(.acornSecondary(small: true)).fixedSize()
            }
        }
        .padding(.horizontal, Space.m).padding(.vertical, Space.s)
        .background(AcornColor.amber.opacity(0.10))
        .overlay(alignment: .bottom) { Rectangle().fill(AcornColor.amber.opacity(0.25)).frame(height: 1) }
        .accessibilityElement(children: .combine)
    }
}
