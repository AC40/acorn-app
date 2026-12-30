import AcornKit
import SwiftUI

@MainActor
final class ThreadPlace {
    fileprivate(set) var visible: Set<String> = []
    var question: String?

    func next(_ by: Int, in rows: [ThreadRow]) -> Int? {
        let shown = rows.indices.filter { visible.contains(rows[$0].id) }
        let here = question.flatMap { q in visible.contains(q) ? rows.firstIndex { $0.id == q } : nil }
        if by < 0 {
            guard let from = here ?? shown.first else { return rows.lastIndex(where: \.isQuestion) }
            return rows[..<from].lastIndex(where: \.isQuestion)
        }
        guard let from = here ?? shown.first else { return nil }
        return rows[(from + 1)...].firstIndex(where: \.isQuestion)
    }
}

extension ThreadRow {
    var isQuestion: Bool {
        guard case .item(let item, _, _) = self, case .userMessage(let d) = item.payload else { return false }
        return d.source?.kind != .email
    }

    var isBotText: Bool {
        guard case .item(let item, _, _) = self else { return false }
        return item.kind == .assistantMessage
    }
}

struct TrackPlace: ViewModifier {
    var id: String
    var place: ThreadPlace

    func body(content: Content) -> some View {
        content.onScrollVisibilityChange(threshold: 0.02) { on in
            if on { place.visible.insert(id) } else { place.visible.remove(id) }
        }
        .onDisappear { place.visible.remove(id) }
    }
}

public enum ThreadWidth: String, CaseIterable, Identifiable, Sendable {
    case narrow, normal, wide, full

    public static let key = "threadWidth"
    public var id: String { rawValue }
    public var title: String {
        switch self {
        case .narrow: String(localized: "Narrow")
        case .normal: String(localized: "Normal")
        case .wide: String(localized: "Wide (text)", defaultValue: "Wide")
        case .full: String(localized: "Full")
        }
    }

    public var points: CGFloat {
        #if os(macOS)
        switch self {
        case .narrow: 620
        case .normal: ThreadMetrics.maxWidth
        case .wide: 1000
        case .full: .infinity
        }
        #else
        ThreadMetrics.maxWidth
        #endif
    }
}

struct ThreadWidthFrame: ViewModifier {
    var beyond: CGFloat
    var steadyLines: Bool
    @AppStorage(ThreadWidth.key) private var width: ThreadWidth = .normal
    #if os(macOS)
    @Environment(\.sidebarSlide) private var slide
    #endif

    func body(content: Content) -> some View {
        #if os(macOS)
        if steadyLines, let slide {
            SteadyLines(most: width.points + beyond, open: slide.open, widths: slide.widths) { content.frame(maxWidth: .infinity) }
        } else {
            content.frame(maxWidth: width.points + beyond)
        }
        #else
        content.frame(maxWidth: width.points + beyond)
        #endif
    }
}

extension View {
    func threadWidth(beyond: CGFloat = 0, steadyLines: Bool = false) -> some View { modifier(ThreadWidthFrame(beyond: beyond, steadyLines: steadyLines)) }
}

struct StarterPrompts: View {
    var bot: Bot
    @Environment(AppModel.self) private var app: AppModel?

    var body: some View {
        let list = Starters.prompts(name: bot.name, role: bot.role)
        VStack(spacing: 8) {
            ForEach(list, id: \.self) { text in
                Button {
                    guard let app else { return }
                    app.composerTypeAhead = text
                    app.composerFocusToken += 1
                } label: {
                    HStack(spacing: 10) {
                        Text(text).font(.acornCallout).foregroundStyle(AcornColor.ink).multilineTextAlignment(.leading)
                        Spacer(minLength: 8)
                        Image(systemName: "arrow.up.left").font(.system(size: 10, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
                    }
                    .padding(.horizontal, 14).padding(.vertical, 10)
                    .frame(maxWidth: textScaled(420))
                    .contentShape(Rectangle())
                    .acornSurface(radius: Radius.m)
                }
                .buttonStyle(.plain)
                .accessibilityHint("Puts it into the message field")
            }
        }
        .padding(.top, 12)
    }
}
