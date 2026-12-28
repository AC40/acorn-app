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
        switch state.phase {
        case .waiting: Image(systemName: "hand.raised.fill").foregroundStyle(AcornColor.amber).accessibilityLabel("Needs you")
        case .done: Image(systemName: "checkmark.circle.fill").foregroundStyle(AcornColor.moss).accessibilityLabel("Done")
        case .working:
            if isStale { Image(systemName: "questionmark.circle").foregroundStyle(AcornColor.inkTertiary).accessibilityLabel("Not up to date") } else {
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
