import AcornKit
import SwiftUI

/// The Live Activity on the Lock Screen.
public struct WorkActivityView: View {
    var state: WorkState
    /// Nothing was heard from the server for a while.
    var isStale: Bool

    public init(state: WorkState, isStale: Bool) {
        self.state = state
        self.isStale = isStale
    }

    public var body: some View {
        HStack(alignment: .center, spacing: 12) {
            WorkFace(state: state, size: 44)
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

/// The bot's face; Acorn's mark when the app lock hides who it is.
public struct WorkFace: View {
    var state: WorkState
    var size: CGFloat
    public init(state: WorkState, size: CGFloat) {
        self.state = state
        self.size = size
    }
    public var body: some View {
        if let a = state.avatar { BlobView(avatar: a, animated: false).frame(width: size, height: size) } else {
            AcornMark(showsFace: false).frame(width: size, height: size)
        }
    }
}

/// The time it works, or a sign that it needs the user or is done.
public struct WorkTrailing: View {
    var state: WorkState
    var isStale: Bool
    /// The room for the time. The island gets as wide as this on both sides.
    var width: CGFloat
    public init(state: WorkState, isStale: Bool, width: CGFloat = 56) {
        self.state = state
        self.isStale = isStale
        self.width = width
    }
    public var body: some View {
        switch state.phase {
        case .waiting: Image(systemName: "hand.raised.fill").foregroundStyle(AcornColor.amber).accessibilityLabel("Needs you")
        case .done: Image(systemName: "checkmark.circle.fill").foregroundStyle(AcornColor.moss).accessibilityLabel("Done")
        case .working:
            if isStale { Image(systemName: "questionmark.circle").foregroundStyle(AcornColor.inkTertiary).accessibilityLabel("Not up to date") } else {
                // Counts by itself, and stops when nobody can say that it is still true.
                Text(timerInterval: state.startedAt...state.seenAt.addingTimeInterval(WorkState.life), countsDown: false, showsHours: true)
                    .font(.subheadline.monospacedDigit()).foregroundStyle(AcornColor.accent).multilineTextAlignment(.trailing)
                    .lineLimit(1).minimumScaleFactor(0.6).frame(maxWidth: width, alignment: .trailing)
            }
        }
    }
}

public enum WorkText {
    public static func title(_ s: WorkState, isStale: Bool) -> String {
        let name = s.name ?? String(localized: "A bot")
        switch s.phase {
        case .done: return String(localized: "\(name) is done")
        case .waiting: return String(localized: "\(name) needs you")
        case .working: return isStale ? String(localized: "\(name) was working") : String(localized: "\(name) is working")
        }
    }

    public static func detail(_ s: WorkState, isStale: Bool) -> String {
        let seen = s.seenAt.formatted(date: .omitted, time: .shortened)
        if s.phase == .done { return String(localized: "Open Acorn to see the result.") }
        if isStale { return String(localized: "As of \(seen). Open Acorn for the latest.") }
        var text = s.detail.flatMap { $0.isEmpty ? nil : $0 } ?? (s.phase == .waiting ? String(localized: "Open Acorn to answer.") : String(localized: "As of \(seen)"))
        if s.others > 0 { text += " · " + (s.others == 1 ? String(localized: "1 more bot works") : String(localized: "\(s.others) more bots work")) }
        return text
    }
}

#if os(iOS)
/// Settings › Notifications: the Live Activity, and what it cannot do.
struct LiveActivitySetting: View {
    @AppStorage(WorkActivityController.key) private var isOn = true
    @Environment(AppModel.self) private var app

    var body: some View {
        SettingsGroup(String(localized: "Live Activity"), footer: String(localized: "Acorn sends no push notifications, so iOS updates the Live Activity only while Acorn still runs: for a short time after you leave it. After that it shows when Acorn last heard from the bot.")) {
            SettingsRow(title: String(localized: "Show working bots"), subtitle: String(localized: "On the Lock Screen and in the Dynamic Island, after you leave Acorn.")) {
                Toggle("Show working bots", isOn: $isOn).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                    .accessibilityIdentifier("settings.notifications.liveActivity")
            }
        }
        .onChange(of: isOn) { _, on in if !on { app.system?.activity.end() } }
    }
}
#endif
