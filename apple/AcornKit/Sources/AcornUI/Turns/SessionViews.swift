import SwiftUI

extension BotContext {
    static let worthShowing = 0.5
    static var notYet: String { String(localized: "The size shows after the next answer, if the brain reports it.") }

    var words: String {
        guard let windowTokens, windowTokens > 0 else { return usedTokens.tokens }
        return String(localized: "\(usedTokens.compact) of \(windowTokens.compact) tokens")
    }

    var percent: String? {
        guard let windowTokens, windowTokens > 0 else { return nil }
        return "\(Int((Double(usedTokens) / Double(windowTokens) * 100).rounded()))%"
    }

    var tint: Color {
        switch share ?? 0 {
        case ..<0.75: AcornColor.accent
        case ..<0.9: AcornColor.amber
        default: AcornColor.rust
        }
    }
}

struct ContextRing: View {
    var bot: Bot
    @State private var open = false

    var body: some View {
        if let context = bot.context, let share = context.share, share >= BotContext.worthShowing || open {
            Button { open.toggle() } label: {
                ring(share, context.tint)
                    #if os(macOS)
                    .frame(width: textScaled(24), height: textScaled(24))
                    #else
                    .frame(width: textScaled(26), height: textScaled(24))
                    #endif
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("The session is \(context.percent ?? "") full")
            .accessibilityLabel("Session \(context.percent ?? "") full")
            .accessibilityIdentifier("composer.context")
            .popover(isPresented: $open, arrowEdge: Self.arrowEdge) {
                ContextPopover(bot: bot, context: context) { open = false }
                    .presentationCompactAdaptation(.popover)
            }
            .transition(.pop)
        }
    }

    /// Above the message field on both. The iPhone means the edge of the
    /// popover here, the Mac that of the ring.
    #if os(iOS)
    private static let arrowEdge = Edge.bottom
    #else
    private static let arrowEdge = Edge.top
    #endif

    private func ring(_ share: Double, _ tint: Color) -> some View { ContextRingMark(share: share, tint: tint) }
}

struct ContextRingMark: View {
    var share: Double
    var tint: Color
    var size: CGFloat = 14

    var body: some View {
        ZStack {
            Circle().stroke(AcornColor.inkTertiary.opacity(0.3), lineWidth: 2.5)
            Circle().trim(from: 0, to: share).stroke(tint, style: StrokeStyle(lineWidth: 2.5, lineCap: .round)).rotationEffect(.degrees(-90))
        }
        .frame(width: textScaled(size), height: textScaled(size))
        .accessibilityHidden(true)
    }
}

enum SessionStep: CaseIterable, Identifiable {
    case compact, fresh, side

    var id: Self { self }

    var action: AppAction {
        switch self {
        case .compact: .compact
        case .fresh: .freshSession
        case .side: .sideQuestion
        }
    }

    func title(sideIsOpen: Bool) -> String {
        switch self {
        case .compact: String(localized: "Compact")
        case .fresh: String(localized: "Start Fresh")
        case .side: sideIsOpen ? String(localized: "Open Side Question") : String(localized: "Ask on the Side…")
        }
    }

    func explanation(sideIsOpen: Bool) -> String {
        switch self {
        case .compact: String(localized: "Sums up the older part of the session to make room.")
        case .fresh: String(localized: "The bot forgets the earlier messages. Memory, files and this chat stay.")
        case .side: sideIsOpen ? String(localized: "Goes back to your question beside the chat.") : String(localized: "Asks a question beside the chat. Running work goes on.")
        }
    }

    @MainActor func run(_ bot: Bot, _ app: AppModel) {
        switch self {
        case .compact: app.compactSession(bot)
        case .fresh: app.freshSession(bot)
        case .side: app.askSide(bot)
        }
    }
}

struct SessionMenu: View {
    var bot: Bot
    var leave: () -> Void = {}
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        let sideIsOpen = !store.side(of: bot.id).isDraft
        Menu {
            ForEach(SessionStep.allCases) { step in
                Button { leave(); step.run(bot, app) } label: {
                    Label {
                        Text(step.title(sideIsOpen: sideIsOpen))
                        Text(Self.note(step, sideIsOpen: sideIsOpen))
                    } icon: {
                        Image(systemName: step.action.symbol)
                    }
                }
                .accessibilityIdentifier("session.\(step)")
            }
        } label: {
            Image(systemName: "ellipsis")
        }
        .menuStyle(.button).buttonStyle(.acornIcon(size: PanelMetrics.control)).menuIndicator(.hidden).fixedSize().fingerMenu()
        .help("Compact, start fresh or ask on the side")
        .accessibilityLabel("Session actions")
        .accessibilityIdentifier("session.menu")
    }

    static func note(_ step: SessionStep, sideIsOpen: Bool) -> String {
        #if os(macOS)
        step.action.hint(step.explanation(sideIsOpen: sideIsOpen))
        #else
        step.explanation(sideIsOpen: sideIsOpen)
        #endif
    }
}

private struct ContextPopover: View {
    var bot: Bot
    var context: BotContext
    var close: () -> Void
    @Environment(AppModel.self) private var app

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Session \(context.percent ?? "") full").font(.acornHeadline).foregroundStyle(AcornColor.ink)
                Text(context.words).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            ContextBar(context: context)
            Text("When it is full, \(bot.name) sums up the older part by itself. Compact does that now. A fresh session starts empty; memory, files and this chat stay.")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 8) {
                Button("Compact") { app.compactSession(bot); close() }
                    .buttonStyle(.acornPrimary(small: true))
                    .help(AppAction.compact.hint(String(localized: "Sum up the older part now")))
                    .accessibilityIdentifier("context.compact")
                Button("Start Fresh") { app.freshSession(bot); close() }
                    .buttonStyle(.acornSecondary(small: true))
                    .help(AppAction.freshSession.hint(String(localized: "Start with an empty session")))
                    .accessibilityIdentifier("context.fresh")
            }
        }
        .padding(16)
        .frame(width: textScaled(290), alignment: .leading)
    }
}

struct ContextBar: View {
    var context: BotContext

    var body: some View {
        if let share = context.share {
            Capsule().fill(AcornColor.inkTertiary.opacity(0.25)).frame(height: 5)
                .overlay(alignment: .leading) {
                    GeometryReader { geo in
                        Capsule().fill(context.tint).frame(width: max(5, geo.size.width * share))
                    }
                }
                .accessibilityHidden(true)
        }
    }
}

struct SessionRows: View {
    var bot: Bot
    #if os(iOS)
    @Environment(\.dismiss) private var dismiss
    #endif

    var body: some View {
        HStack(alignment: .center, spacing: 10) {
            if let context = bot.context {
                VStack(alignment: .leading, spacing: 6) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(context.words).font(.acornCallout).foregroundStyle(AcornColor.ink)
                        Spacer(minLength: 8)
                        if let p = context.percent { Text(p).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).monospacedDigit() }
                    }
                    ContextBar(context: context)
                }
                .accessibilityElement(children: .combine)
            } else {
                Text(BotContext.notYet)
                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            SessionMenu(bot: bot, leave: leave)
        }
    }

    private func leave() {
        #if os(iOS)
        dismiss()
        #endif
    }
}

struct FreshSessionDivider: View {
    var item: Item
    var bot: Bot
    @Environment(\.threadLastUserSeq) private var lastUserSeq
    @Environment(AppModel.self) private var app

    var body: some View {
        LabeledRule {
            HStack(spacing: 6) {
                Image(systemName: AppAction.freshSession.symbol).font(.system(size: 10, weight: .semibold)).foregroundStyle(AcornColor.accent)
                Text("Fresh session").font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
                if lastUserSeq < item.seq {
                    Button("Undo") { app.undoFreshSession(bot.id) }
                        .buttonStyle(.acornLink)
                        .accessibilityIdentifier("fresh.undo")
                }
            }
            .fixedSize()
        }
        .padding(.vertical, 8)
        .help("\(bot.name) starts with an empty session here. Memory and files stay.")
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Fresh session. \(bot.name) does not have the messages above in mind any more.")
    }
}

struct CompactionView: View {
    var item: Item
    var data: CompactionData
    @State private var expanded = false

    private var summary: String? { item.text.flatMap { $0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : $0 } }
    private var failed: Bool { item.status == .error || data.error != nil }
    private var working: Bool { item.status == .streaming && !failed }
    private var tint: Color { failed ? AcornColor.rust : AcornColor.plum }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if summary != nil, !working, !failed {
                Button { Motion.toggle(opening: !expanded) { expanded.toggle() } } label: { head.contentShape(Rectangle()) }
                    .buttonStyle(.plain)
                    .accessibilityHint(expanded ? "Hides the summary" : "Shows the summary")
            } else {
                head
            }
            if expanded, let summary {
                MarkdownView(summary, size: .callout, color: AcornColor.inkSecondary).transition(.reveal)
            }
        }
        .padding(12)
        .acornSurface(tint.opacity(0.06), stroke: tint.opacity(0.2), dash: [4, 3])
        .padding(.leading, ThreadMetrics.contentInset)
        .accessibilityIdentifier("thread.compaction")
    }

    private var head: some View {
        HStack(spacing: 8) {
            Image(systemName: failed ? "exclamationmark.triangle" : "text.append").foregroundStyle(tint).frame(width: textScaled(18))
            VStack(alignment: .leading, spacing: 1) {
                Text(title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
            if working {
                ProgressView().controlSize(.small)
            } else if summary != nil, !failed {
                Image(systemName: "chevron.down").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                    .rotationEffect(.degrees(expanded ? 180 : 0))
            }
        }
    }

    private var title: String {
        if failed { return String(localized: "Couldn’t compact the session") }
        if working { return String(localized: "Compacting the session…") }
        return summary == nil ? String(localized: "Session compacted") : String(localized: "Earlier conversation summarized")
    }

    private var detail: String {
        if failed { return String(localized: "The session goes on as it was.") + (data.error.map { " " + String(localized: "The brain said: \($0)") } ?? "") }
        if working { return String(localized: "The chat stays as it is.") }
        if let before = data.before, let after = data.after { return String(localized: "\(reason) · \(before.compact) → \(after.compact) tokens") }
        return reason
    }

    private var reason: String {
        switch data.reason {
        case .switch: String(localized: "For the brain switch")
        case .contextLimit: String(localized: "The context window was getting full")
        case .manual: String(localized: "On your request")
        case .unknown: String(localized: "Summary")
        }
    }
}
