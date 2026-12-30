import AcornKit
import SwiftUI

struct ConnectionBanner: View {
    var state: StreamState
    var reconnect: () -> Void
    @Environment(\.dynamicTypeSize) private var typeSize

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
        case .unauthorized: Message(icon: "key.slash", title: String(localized: "This device was signed out."), detail: .text(String(localized: "Pair it again in Settings › Devices.")))
        default: nil
        }
    }

    static func announcement(from old: StreamState, to new: StreamState) -> Announcement? {
        if message(old) != nil, new == .connected { return Announcement(String(localized: "Connected again")) }
        guard message(old) == nil || new == .unauthorized, let now = message(new) else { return nil }
        return Announcement(now.title, isUrgent: true)
    }

    var body: some View {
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

    private static let inset = Space.xs
    private static let radius = Space.xxl
    private static let shape = RoundedRectangle(cornerRadius: radius, style: .continuous)
    private static let buttonShape = RoundedRectangle(cornerRadius: Radius.inside(radius, inset: inset), style: .continuous)
    private static let minHeight: CGFloat = PlatformTouch.isTouch ? 44 : 36

    private func banner(_ message: Message) -> some View {
        let tall = typeSize.isAccessibilitySize
        let row = tall ? AnyLayout(VStackLayout(spacing: 0)) : AnyLayout(HStackLayout(spacing: Space.s))
        return row {
            HStack(spacing: Space.s) {
                Image(systemName: message.icon).foregroundStyle(AcornColor.amber)
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: Space.s) { words(message) }.lineLimit(1)
                    VStack(alignment: .leading, spacing: 1) { words(message) }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.leading, Space.m).padding(.trailing, tall || state == .unauthorized ? Space.m : 0).padding(.vertical, Space.s)
            if state != .unauthorized {
                Button(action: reconnect) {
                    Text("Reconnect").font(.acornCallout.weight(.medium))
                        .padding(.horizontal, Space.m).padding(.vertical, tall ? Space.s : 0)
                        .frame(maxWidth: tall ? .infinity : nil, maxHeight: .infinity)
                }
                .buttonStyle(.acornFloating(in: Self.buttonShape, insideGlass: true, fingerRoom: Self.inset))
                .fixedSize(horizontal: !tall, vertical: tall)
            }
        }
        .frame(minHeight: Self.minHeight)
        .fixedSize(horizontal: false, vertical: true)
        .background(AcornColor.amber.opacity(0.12), in: Self.shape)
        .acornFloating(in: Self.shape)
        .padding(.horizontal, PageMetrics.horizontal).padding(.vertical, Space.xs)
        .accessibilityElement(children: .combine)
    }
}
