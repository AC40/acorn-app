import AcornKit
import SwiftUI

public struct WorkActivityView: View {
    var state: WorkState
    var isStale: Bool

    public init(state: WorkState, isStale: Bool) {
        self.state = state
        self.isStale = isStale
    }

    public var body: some View {
        if state.bots.count > 1 { WorkColumns(state: state, isStale: isStale).padding(.horizontal, 12).padding(.vertical, 14) } else { one }
    }

    private var one: some View {
        HStack(alignment: .center, spacing: 12) {
            WorkFace(bot: state.bots.first, size: 44)
            VStack(alignment: .leading, spacing: 2) {
                Text(WorkText.title(state, isStale: isStale)).font(.headline).foregroundStyle(AcornColor.ink).lineLimit(1)
                Text(WorkText.detail(state, isStale: isStale)).font(.subheadline).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
            }
            Spacer(minLength: 4)
            WorkTrailing(state: state, isStale: isStale)
        }
        .padding(16)
        .accessibilityElement(children: .combine)
    }
}

public struct WorkColumns: View {
    var state: WorkState
    var isStale: Bool
    private let size: CGFloat = 44

    public init(state: WorkState, isStale: Bool) {
        self.state = state
        self.isStale = isStale
    }

    public var body: some View {
        VStack(spacing: 8) {
            HStack(alignment: .top, spacing: 4) {
                ForEach(Array(state.bots.enumerated()), id: \.offset) { _, bot in
                    Link(destination: bot.link.url) {
                        column(WorkText.short(bot)) { WorkFace(bot: bot, size: size, showsPhase: true, isStale: isStale) }
                    }
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(WorkText.title(bot, isStale: isStale))
                    .accessibilityAddTraits(.isLink)
                }
                if state.rest > 0 {
                    Link(destination: DeepLink.inbox.url) {
                        column(nil) { Text("+\(state.rest)").font(.title3.weight(.semibold).monospacedDigit()).foregroundStyle(AcornColor.inkSecondary) }
                    }
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(String(localized: "\(state.rest) more"))
                    .accessibilityAddTraits(.isLink)
                }
            }
            if isStale, !state.isDone {
                Text(WorkText.asOf(state)).font(.caption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).minimumScaleFactor(0.7)
            }
        }
        .dynamicTypeSize(...DynamicTypeSize.accessibility1)
    }

    private func column(_ name: String?, @ViewBuilder face: () -> some View) -> some View {
        VStack(spacing: 6) {
            face().frame(height: size)
            if let name { Text(name).font(.caption.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1).minimumScaleFactor(0.8) }
        }
        .frame(maxWidth: .infinity)
        .contentShape(.rect)
    }
}

public struct WorkFace: View {
    var bot: WorkBot?
    var size: CGFloat
    var showsPhase: Bool
    var isStale: Bool

    public init(bot: WorkBot?, size: CGFloat, showsPhase: Bool = false, isStale: Bool = false) {
        self.bot = bot
        self.size = size
        self.showsPhase = showsPhase
        self.isStale = isStale
    }

    public var body: some View {
        face.frame(width: size, height: size).overlay(alignment: .bottomTrailing) {
            if showsPhase, let mark {
                Image(systemName: mark.symbol).symbolRenderingMode(.palette).foregroundStyle(AcornColor.canvas, mark.tint)
                    .font(.system(size: size * 0.34, weight: .semibold)).offset(x: size * 0.16, y: size * 0.12)
                    .accessibilityHidden(true)
            }
        }
    }

    @ViewBuilder private var face: some View {
        if let a = bot?.avatar { BlobView(avatar: inPixelsOfItsPlace(a), mood: showsPhase ? mood : .idle, animated: false) } else { AcornMark(showsFace: false) }
    }

    private func inPixelsOfItsPlace(_ avatar: Avatar) -> Avatar {
        guard let picture = avatar.picture, let small = ImageMarkup.decode(picture, maxSide: Int(size * 3)) else { return avatar }
        var a = avatar
        a.picture = ImageMarkup.encode(small, jpeg: true)
        return a
    }

    private var mood: BlobMood {
        switch bot?.phase {
        case .waiting: .waiting
        case .working: isStale ? .idle : .working
        case .done, nil: .idle
        }
    }

    private var mark: (symbol: String, tint: Color)? {
        switch bot?.phase {
        case .waiting: ("hand.raised.circle.fill", AcornColor.amber)
        case .working: isStale ? ("questionmark.circle.fill", AcornColor.inkTertiary) : ("ellipsis.circle.fill", AcornColor.accent)
        case .done: ("checkmark.circle.fill", AcornColor.moss)
        case nil: nil
        }
    }
}

public struct WorkFaces: View {
    var state: WorkState
    public init(state: WorkState) { self.state = state }

    private var faces: ArraySlice<WorkBot> { state.bots.prefix(state.bots.contains { $0.avatar == nil } ? 1 : 3) }

    public var body: some View {
        HStack(spacing: -2) {
            ForEach(Array(faces.enumerated()), id: \.offset) { _, bot in WorkFace(bot: bot, size: 22) }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(state.bots.count > 1 ? String(localized: "\(state.count) bots") : WorkText.title(state, isStale: false))
    }
}

public struct WorkTrailing: View {
    var state: WorkState
    var isStale: Bool
    var width: CGFloat
    public init(state: WorkState, isStale: Bool, width: CGFloat = 56) {
        self.state = state
        self.isStale = isStale
        self.width = width
    }

    public var body: some View {
        if state.bots.count > 1 { count } else if let bot = state.bots.first { one(bot) }
    }

    private var count: some View {
        HStack(spacing: 3) {
            if state.needsUser { Image(systemName: "hand.raised.fill").accessibilityLabel("Needs you") } else if state.isDone {
                Image(systemName: "checkmark.circle.fill").accessibilityLabel("Done")
            } else if isStale { Image(systemName: "questionmark.circle").accessibilityLabel("Not up to date") }
            Text("\(state.count)").font(.subheadline.weight(.semibold).monospacedDigit())
        }
        .foregroundStyle(state.needsUser ? AcornColor.amber : state.isDone ? AcornColor.moss : isStale ? AcornColor.inkTertiary : AcornColor.accent)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private func one(_ bot: WorkBot) -> some View {
        switch bot.phase {
        case .waiting: Image(systemName: "hand.raised.fill").foregroundStyle(AcornColor.amber).accessibilityLabel("Needs you")
        case .done: Image(systemName: "checkmark.circle.fill").foregroundStyle(AcornColor.moss).accessibilityLabel("Done")
        case .working:
            if isStale { Image(systemName: "questionmark.circle").foregroundStyle(AcornColor.inkTertiary).accessibilityLabel("Not up to date") } else {
                Text(timerInterval: bot.startedAt...max(bot.startedAt, state.seenAt.addingTimeInterval(WorkState.life)), countsDown: false, showsHours: true)
                    .font(.subheadline.monospacedDigit()).foregroundStyle(AcornColor.accent).multilineTextAlignment(.trailing)
                    .lineLimit(1).minimumScaleFactor(0.6).frame(maxWidth: width, alignment: .trailing)
            }
        }
    }
}

public enum WorkText {
    public static func title(_ s: WorkState, isStale: Bool) -> String { s.bots.first.map { title($0, isStale: isStale) } ?? "" }

    public static func title(_ b: WorkBot, isStale: Bool) -> String {
        let name = b.name ?? String(localized: "A bot")
        switch b.phase {
        case .done: return String(localized: "\(name) is done")
        case .waiting: return String(localized: "\(name) needs you")
        case .working: return isStale ? String(localized: "\(name) was working") : String(localized: "\(name) is working")
        }
    }

    static func short(_ b: WorkBot) -> String {
        if let name = b.name { return name }
        switch b.phase {
        case .waiting: return String(localized: "Needs you")
        case .working: return String(localized: "Working")
        case .done: return String(localized: "Done")
        }
    }

    static func asOf(_ s: WorkState) -> String {
        String(localized: "As of \(s.seenAt.formatted(date: .omitted, time: .shortened)). Open Acorn for the latest.")
    }

    public static func detail(_ s: WorkState, isStale: Bool) -> String {
        if s.isDone { return String(localized: "Open Acorn to see the result.") }
        if isStale { return asOf(s) }
        if let detail = s.detail, !detail.isEmpty { return detail }
        return s.needsUser ? String(localized: "Open Acorn to answer.") : String(localized: "As of \(s.seenAt.formatted(date: .omitted, time: .shortened))")
    }
}

#if os(iOS)
struct LiveActivitySetting: View {
    @AppStorage(WorkActivityController.key) private var isOn = true
    @Environment(AppModel.self) private var app

    var body: some View {
        SettingsGroup(String(localized: "Live Activity"), footer: String(localized: "Without push notifications, iOS only updates Live Activities briefly after leaving Acorn. After that, they show the last known status.")) {
            SettingsRow(title: String(localized: "Show working bots"), subtitle: String(localized: "Lock Screen and Dynamic Island.")) {
                Toggle("Show working bots", isOn: $isOn).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                    .accessibilityIdentifier("settings.notifications.liveActivity")
            }
        }
        .onChange(of: isOn) { _, on in if !on { app.system?.activity.end() } }
    }
}
#endif
