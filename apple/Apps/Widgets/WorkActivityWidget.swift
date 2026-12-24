#if os(iOS)
import AcornKit
import AcornUI
import ActivityKit
import SwiftUI
import WidgetKit

/// The Live Activity: Lock Screen and Dynamic Island.
struct WorkActivityWidget: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: WorkActivityAttributes.self) { context in
            let _ = AcornTheme.useShared()
            // The system picks the side of the text and of the background on
            // its own, and not the same one: cream on white was not readable.
            let side = AppearanceMode.shared ?? .dark
            WorkActivityView(state: context.state, isStale: context.isStale)
                .environment(\.colorScheme, side)
                .activityBackgroundTint(AcornColor.canvas.fixed(side))
                .activitySystemActionForegroundColor(AcornColor.ink.fixed(side))
                .widgetURL(context.state.link.url)
        } dynamicIsland: { context in
            let _ = AcornTheme.useShared()
            let s = context.state, stale = context.isStale
            return DynamicIsland {
                DynamicIslandExpandedRegion(.leading) { WorkFace(state: s, size: 40).padding(.leading, 4) }
                DynamicIslandExpandedRegion(.trailing) { WorkTrailing(state: s, isStale: stale).environment(\.colorScheme, .dark).padding(.trailing, 4) }
                DynamicIslandExpandedRegion(.center) { Text(WorkText.title(s, isStale: stale)).font(.headline).lineLimit(1) }
                DynamicIslandExpandedRegion(.bottom) { Text(WorkText.detail(s, isStale: stale)).font(.subheadline).foregroundStyle(.secondary).lineLimit(2) }
            } compactLeading: {
                WorkFace(state: s, size: 22)
            } compactTrailing: {
                WorkTrailing(state: s, isStale: stale, width: 42).environment(\.colorScheme, .dark)
            } minimal: {
                WorkFace(state: s, size: 22)
            }
            .widgetURL(s.link.url)
        }
    }
}
#endif
