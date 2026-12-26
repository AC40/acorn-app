import AcornKit
import SwiftUI

/// Which rows are on screen. Not observed: it changes on every scroll.
@MainActor
final class ThreadPlace {
    fileprivate(set) var visible: Set<String> = []
    /// The question the last jump went to; it counts while it is on screen.
    var question: String?

    /// The user's question before or after what is on screen, as an index
    /// into the rows. nil: there is none.
    func next(_ by: Int, in rows: [ThreadRow]) -> Int? {
        let shown = rows.indices.filter { visible.contains(rows[$0].id) }
        let here = question.flatMap { q in visible.contains(q) ? rows.firstIndex { $0.id == q } : nil }
        if by < 0 {
            // From the end the last question is the one on screen, if its start is out of sight.
            guard let from = here ?? shown.first else { return rows.lastIndex(where: \.isQuestion) }
            // In the middle of an answer: its own question. At a question: the one before.
            return rows[..<from].lastIndex(where: \.isQuestion)
        }
        guard let from = here ?? shown.first else { return nil }
        return rows[(from + 1)...].firstIndex(where: \.isQuestion)
    }
}

extension ThreadRow {
    /// A message the user wrote (not a mail that came in).
    var isQuestion: Bool {
        guard case .item(let item, _) = self, case .userMessage(let d) = item.payload else { return false }
        return d.source?.kind != .email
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

// MARK: - Width

/// How wide the text of a chat may become (Mac).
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

/// The width of the thread, the message field and the bars over it.
struct ThreadWidthFrame: ViewModifier {
    /// The bars reach a little further than the text.
    var beyond: CGFloat = 0
    @AppStorage(ThreadWidth.key) private var width: ThreadWidth = .normal

    func body(content: Content) -> some View { content.frame(maxWidth: width.points + beyond) }
}

extension View {
    func threadWidth(beyond: CGFloat = 0) -> some View { modifier(ThreadWidthFrame(beyond: beyond)) }
}

// MARK: - Starters

/// A few first messages for a bot nobody has written to yet. A tap puts the
/// words into the message field; sending stays with the user.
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
